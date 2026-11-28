package requestrecord

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/request_record_setting"
)

const (
	// queueSize 是等待写盘的记录上限。队列满时直接丢弃新记录（计入 dropped），绝不阻塞请求。
	queueSize      = 2048
	writerCount    = 2
	pruneInterval  = time.Minute
	staleTempAfter = 10 * time.Minute
	// minFreeCheckInterval 控制磁盘剩余空间检查的最小间隔，避免每次写入都 statfs。
	minFreeCheckInterval = 10 * time.Second
	defaultDir           = "/data/request-records"
	dirEnv               = "REQUEST_RECORD_DIR"
)

// manager 是进程内唯一的记录管理器：持有存储、写盘队列和后台任务。
type manager struct {
	store *store
	queue chan *Record
	// queued 记录每条排队记录占用的预算，写盘或丢弃后归还。
	queued sync.Map // *Record -> int64

	startOnce sync.Once
	stopOnce  sync.Once
	cancel    context.CancelFunc
	wg        sync.WaitGroup

	lastError   atomic.Value // string
	pausedMu    sync.Mutex
	pausedWhy   string
	lastFreeAt  time.Time
	freeAllowed bool

	// anonLimiter 限制「未通过鉴权」的请求的记录速率，见 allowAnonymous。
	anonMu     sync.Mutex
	anonWindow int64
	anonCount  int

	// capReached 为 true 表示总占用已达到存储上限，写入暂停，直到清理腾出空间。
	capReached atomic.Bool
}

var (
	defaultManager     *manager
	defaultManagerOnce sync.Once
)

func getManager() *manager {
	defaultManagerOnce.Do(func() {
		dir := common.GetEnvOrDefaultString(dirEnv, defaultDir)
		defaultManager = &manager{store: newStore(dir), queue: make(chan *Record, queueSize)}
	})
	return defaultManager
}

// Dir 返回记录目录（只读展示用）。
func Dir() string { return getManager().store.root }

// Start 启动后台写盘与清理协程；幂等。未开启功能时协程空转，开销可忽略。
func Start() {
	m := getManager()
	m.startOnce.Do(func() {
		ctx, cancel := context.WithCancel(context.Background())
		m.cancel = cancel
		for i := 0; i < writerCount; i++ {
			m.wg.Add(1)
			go m.writeLoop(ctx)
		}
		m.wg.Add(1)
		go m.pruneLoop(ctx)
	})
}

// Stop 在进程退出时调用：停止接收，尽量把队列里已有的记录写完。
func Stop(ctx context.Context) error {
	m := getManager()
	var err error
	m.stopOnce.Do(func() {
		if m.cancel == nil {
			return
		}
		m.cancel()
		done := make(chan struct{})
		go func() { m.wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-ctx.Done():
			err = ctx.Err()
		}
	})
	return err
}

func (m *manager) setLastError(err error) {
	if err != nil {
		m.lastError.Store(err.Error())
	}
}

// enqueue 非阻塞入队。队列满、或排队中的记录已占满内存预算时丢弃并计数。
// 排队期间的记录同样计入内存预算：磁盘或 gzip 变慢时，队列不能无限占用内存。
func (m *manager) enqueue(record *Record) {
	footprint := recordFootprint(record)
	limit := int64(request_record_setting.Get().MemoryBudgetMB) << 20
	if !budget.reserve(footprint, limit) {
		m.store.dropped.Add(1)
		return
	}
	m.queued.Store(record, footprint)
	select {
	case m.queue <- record:
	default:
		m.releaseQueued(record)
		m.store.dropped.Add(1)
	}
}

func (m *manager) releaseQueued(record *Record) {
	if value, ok := m.queued.LoadAndDelete(record); ok {
		budget.release(value.(int64))
	}
}

func (m *manager) writeLoop(ctx context.Context) {
	defer m.wg.Done()
	for {
		select {
		case record := <-m.queue:
			m.persist(record)
		case <-ctx.Done():
			// 退出前把队列里剩下的写完，但不再等待新的。
			for {
				select {
				case record := <-m.queue:
					m.persist(record)
				default:
					return
				}
			}
		}
	}
}

func (m *manager) persist(record *Record) {
	defer m.releaseQueued(record)
	defer func() {
		if r := recover(); r != nil {
			m.store.writeFailures.Add(1)
		}
	}()
	payload, err := common.Marshal(record)
	if err != nil {
		m.store.writeFailures.Add(1)
		m.setLastError(err)
		return
	}
	if err := m.store.write(record.Overview.RequestID, payload); err != nil {
		m.store.writeFailures.Add(1)
		m.setLastError(err)
		return
	}
	m.store.written.Add(1)
}

func (m *manager) pruneLoop(ctx context.Context) {
	defer m.wg.Done()
	ticker := time.NewTicker(pruneInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.pruneOnce()
		}
	}
}

// pruneOnce 按当前设置清理一次。功能关闭时仍会清理过期数据，避免关闭后文件永久滞留；
// 删除只受保留期与上限约束，不受开关影响。
func (m *manager) pruneOnce() {
	settings := request_record_setting.Get()
	retention := time.Duration(settings.RetentionDays) * 24 * time.Hour
	maxBytes := int64(settings.MaxTotalGB) << 30
	if _, err := m.store.prune(time.Now().UTC(), retention, maxBytes); err != nil {
		m.setLastError(err)
	}
	m.enforceCurrentHourCap(maxBytes)
	m.store.removeStaleTemp(staleTempAfter)
}

// enforceCurrentHourCap 处理「单个小时内写入量就超过上限」的情形：
// 当前小时目录不会被淘汰（那会删掉刚写入的记录），所以改为达到上限后暂停写入并计入 dropped，
// 等下一次清理腾出空间后自动恢复。
func (m *manager) enforceCurrentHourCap(maxBytes int64) {
	used, _ := m.store.usage()
	m.capReached.Store(maxBytes > 0 && used >= maxBytes)
}

// writesAllowed 判断是否允许继续写入：先看容量上限，再看磁盘剩余空间。结果缓存 10 秒。
func (m *manager) writesAllowed() bool {
	if m.capReached.Load() {
		m.setPausedReason("storage limit reached; waiting for cleanup")
		return false
	}
	settings := request_record_setting.Get()
	minFree := uint64(settings.MinFreeDiskGB) << 30
	if minFree == 0 {
		m.setPaused("")
		return true
	}
	m.pausedMu.Lock()
	defer m.pausedMu.Unlock()
	if time.Since(m.lastFreeAt) < minFreeCheckInterval {
		return m.freeAllowed
	}
	m.lastFreeAt = time.Now()
	if err := os.MkdirAll(m.store.root, 0o700); err != nil {
		m.freeAllowed = false
		m.pausedWhy = "cannot create record directory: " + err.Error()
		m.store.paused.Store(true)
		return false
	}
	_, free, ok := diskSpace(m.store.root)
	if !ok || free >= minFree {
		m.freeAllowed, m.pausedWhy = true, ""
		m.store.paused.Store(false)
		return true
	}
	m.freeAllowed = false
	m.pausedWhy = "free disk space is below the configured minimum"
	m.store.paused.Store(true)
	return false
}

// setPausedReason 只更新暂停原因，不改动磁盘检查的缓存状态。
func (m *manager) setPausedReason(why string) {
	m.pausedMu.Lock()
	m.pausedWhy = why
	m.store.paused.Store(true)
	m.pausedMu.Unlock()
}

func (m *manager) setPaused(why string) {
	m.pausedMu.Lock()
	m.pausedWhy = why
	m.store.paused.Store(why != "")
	m.freeAllowed = why == ""
	m.pausedMu.Unlock()
}

// Status 是状态面板的数据。
type Status struct {
	Enabled          bool   `json:"enabled"`
	Dir              string `json:"dir"`
	UsedBytes        int64  `json:"used_bytes"`
	FileCount        int64  `json:"file_count"`
	OldestAt         int64  `json:"oldest_at"`
	Written          int64  `json:"written"`
	Dropped          int64  `json:"dropped"`
	WriteFailures    int64  `json:"write_failures"`
	Paused           bool   `json:"paused"`
	PausedReason     string `json:"paused_reason"`
	MemoryUsedBytes  int64  `json:"memory_used_bytes"`
	DiskTotalBytes   uint64 `json:"disk_total_bytes"`
	DiskFreeBytes    uint64 `json:"disk_free_bytes"`
	LastError        string `json:"last_error"`
	QueueLength      int    `json:"queue_length"`
	MaxTotalBytes    int64  `json:"max_total_bytes"`
	RetentionSeconds int64  `json:"retention_seconds"`
}

// GetStatus 汇总当前状态。
func GetStatus() Status {
	m := getManager()
	settings := request_record_setting.Get()
	used, files := m.store.usage()
	status := Status{
		Enabled: settings.Enabled, Dir: m.store.root, UsedBytes: used, FileCount: files,
		Written: m.store.written.Load(), Dropped: m.store.dropped.Load(), WriteFailures: m.store.writeFailures.Load(),
		MemoryUsedBytes: budget.Used(), QueueLength: len(m.queue),
		MaxTotalBytes: int64(settings.MaxTotalGB) << 30, RetentionSeconds: int64(settings.RetentionDays) * 86400,
	}
	if oldest := m.store.oldestRecordTime(); !oldest.IsZero() {
		status.OldestAt = oldest.Unix()
	}
	if total, free, ok := diskSpace(m.store.root); ok {
		status.DiskTotalBytes, status.DiskFreeBytes = total, free
	}
	m.pausedMu.Lock()
	// 功能关闭时不会再检查磁盘与容量，旧的暂停状态没有意义，不展示。
	if settings.Enabled {
		status.Paused, status.PausedReason = m.store.paused.Load(), m.pausedWhy
	}
	m.pausedMu.Unlock()
	if v, ok := m.lastError.Load().(string); ok {
		status.LastError = v
	}
	return status
}

// Read 读取一条记录的原始 JSON（已解压）。
func Read(requestID string) ([]byte, error) {
	if !ValidRequestID(requestID) {
		return nil, errors.New("invalid request id")
	}
	return getManager().store.read(requestID)
}

// ClearAll 清空全部记录，返回释放的字节数。
func ClearAll() (int64, error) {
	return getManager().store.clearAll()
}

// anonymousRecordsPerSecond 是未通过鉴权的请求每秒最多记录的条数（全局）。
// 这类请求任何人都能构造：不限速的话，一轮攻击就能占满写盘队列把正常请求的记录挤掉，
// 并用大量小文件耗尽 inode。排查客户请求头问题只需要少量样本，所以限速不影响用途。
const anonymousRecordsPerSecond = 20

// allowAnonymous 判断此刻是否还允许记录一条未通过鉴权的请求。
func (m *manager) allowAnonymous(now time.Time) bool {
	second := now.Unix()
	m.anonMu.Lock()
	defer m.anonMu.Unlock()
	if m.anonWindow != second {
		m.anonWindow, m.anonCount = second, 0
	}
	if m.anonCount >= anonymousRecordsPerSecond {
		return false
	}
	m.anonCount++
	return true
}
