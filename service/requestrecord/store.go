package requestrecord

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// request_id 形如 <UTC 时间 14 位+纳秒 9 位><8 位前缀><8 位随机>，共 39 位字母数字。
// 严格校验后才拼路径，杜绝路径穿越。
var requestIDPattern = regexp.MustCompile(`^[0-9]{23}[A-Za-z0-9]{16}$`)

// ValidRequestID 判断 request_id 是否为网关生成的格式。
func ValidRequestID(id string) bool {
	return requestIDPattern.MatchString(id)
}

// store 管理磁盘上的记录文件：<root>/<YYYYMMDD>/<HH>/<request_id>.json.gz。
// 时间戳取自 request_id 本身，因此由 ID 可直接算出路径，不需要索引。
type store struct {
	root string

	// 统计，状态面板展示。
	written       atomic.Int64
	dropped       atomic.Int64
	writeFailures atomic.Int64
	paused        atomic.Bool

	// sealedUsage 缓存已封闭小时目录的占用（路径 -> dirUsageEntry）。
	sealedUsage sync.Map

	usageMu    sync.Mutex
	usageBytes int64
	usageFiles int64
	usageAt    time.Time
}

func newStore(root string) *store {
	return &store{root: root}
}

// hourDirFor 由 request_id 推出小时目录；ID 格式非法时返回错误。
func (s *store) hourDirFor(id string) (string, error) {
	if !ValidRequestID(id) {
		return "", errors.New("invalid request id")
	}
	return filepath.Join(s.root, id[0:8], id[8:10]), nil
}

func (s *store) pathFor(id string) (string, error) {
	dir, err := s.hourDirFor(id)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, id+".json.gz"), nil
}

// write 先写临时文件再原子改名，避免读到写了一半的文件。
func (s *store) write(id string, payload []byte) error {
	dir, err := s.hourDirFor(id)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	final := filepath.Join(dir, id+".json.gz")
	tmp, err := os.CreateTemp(dir, ".tmp-"+id+"-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	writer, err := gzip.NewWriterLevel(tmp, gzip.BestSpeed)
	if err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := writer.Write(payload); err != nil {
		_ = writer.Close()
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := writer.Close(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	// 先落盘再改名：掉电后要么没有这个文件，要么是完整文件，不会出现读时才报错的半截文件。
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, final); err != nil {
		cleanup()
		return err
	}
	return nil
}

// ErrNotFound 表示没有这条记录（未开启、已过期或被淘汰）。
var ErrNotFound = errors.New("request record not found")

// maxDecompressedBytes 限制读取时解压后的大小，防止异常文件撑爆内存。
// 单条记录最多约 (2+2×重试数) 个正文，每个正文上限 64MB，所以留出 1GB 余量；
// 查看接口把结果直接流给调用方（见 Stream），不会把整份文件同时放进内存两次。
const maxDecompressedBytes = 1 << 30

// read 读取并解压一条记录的原始 JSON。
func (s *store) read(id string) ([]byte, error) {
	path, err := s.pathFor(id)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxDecompressedBytes+1))
	if err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, gzip.ErrChecksum) || errors.Is(err, gzip.ErrHeader) {
			// 写到一半就中断的文件（崩溃、掉电）：对使用者来说等同于没有这条记录。
			return nil, ErrNotFound
		}
		return nil, err
	}
	if len(data) > maxDecompressedBytes {
		return nil, errors.New("request record is too large to read")
	}
	return data, nil
}

type hourDir struct {
	path string
	// start 是该小时的起始时间（UTC），用于判断过期与排序。
	start time.Time
}

// listHourDirs 列出全部小时目录，按时间从旧到新排序。
func (s *store) listHourDirs() ([]hourDir, error) {
	days, err := os.ReadDir(s.root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var result []hourDir
	for _, day := range days {
		if !day.IsDir() || len(day.Name()) != 8 {
			continue
		}
		hours, err := os.ReadDir(filepath.Join(s.root, day.Name()))
		if err != nil {
			continue
		}
		for _, hour := range hours {
			if !hour.IsDir() || len(hour.Name()) != 2 {
				continue
			}
			start, err := time.ParseInLocation("2006010215", day.Name()+hour.Name(), time.UTC)
			if err != nil {
				continue
			}
			result = append(result, hourDir{path: filepath.Join(s.root, day.Name(), hour.Name()), start: start})
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].start.Before(result[j].start) })
	return result, nil
}

func dirUsage(path string) (bytes int64, files int64) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return 0, 0
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		bytes += info.Size()
		if strings.HasSuffix(entry.Name(), ".json.gz") {
			files++
		}
	}
	return bytes, files
}

// removeHourDir 删除一个小时目录；若其所在日目录已空则一并删除。
func (s *store) removeHourDir(dir hourDir) error {
	if err := os.RemoveAll(dir.path); err != nil {
		return err
	}
	dayDir := filepath.Dir(dir.path)
	if entries, err := os.ReadDir(dayDir); err == nil && len(entries) == 0 {
		_ = os.Remove(dayDir)
	}
	return nil
}

// PruneResult 是一次清理的结果。
type PruneResult struct {
	RemovedDirs   int
	RemovedBytes  int64
	RemainedBytes int64
	RemainedFiles int64
}

// prune 删除超过保留期的小时目录；之后若总占用仍超过上限，从最旧的小时目录开始继续删。
// 最新的一个小时目录始终保留，避免刚写入的记录被淘汰。
//
// 过期判断只看目录名，不 stat 任何文件；只有统计占用时才读目录内容，且已封闭（早于当前小时）
// 的目录大小会被缓存，每分钟的清理不再随历史文件数线性变慢。
// 单个目录删除失败只记录并继续处理下一个，不会让整个清理停摆。
func (s *store) prune(now time.Time, retention time.Duration, maxTotalBytes int64) (PruneResult, error) {
	var result PruneResult
	dirs, err := s.listHourDirs()
	if err != nil {
		return result, err
	}
	cutoff := now.Add(-retention)
	currentHour := now.UTC().Truncate(time.Hour)
	type sized struct {
		hourDir
		bytes, files int64
	}
	var firstErr error
	remember := func(err error) {
		if firstErr == nil {
			firstErr = err
		}
	}
	remaining := make([]sized, 0, len(dirs))
	for _, dir := range dirs {
		if dir.start.Add(time.Hour).Before(cutoff) {
			bytes, files := s.cachedDirUsage(dir, currentHour)
			if err := s.removeHourDir(dir); err != nil {
				remember(err)
				remaining = append(remaining, sized{dir, bytes, files})
				continue
			}
			s.forgetDirUsage(dir.path)
			result.RemovedDirs++
			result.RemovedBytes += bytes
			continue
		}
		bytes, files := s.cachedDirUsage(dir, currentHour)
		remaining = append(remaining, sized{dir, bytes, files})
	}
	var total int64
	for _, item := range remaining {
		total += item.bytes
	}
	for len(remaining) > 1 && maxTotalBytes > 0 && total > maxTotalBytes {
		oldest := remaining[0]
		remaining = remaining[1:]
		if err := s.removeHourDir(oldest.hourDir); err != nil {
			remember(err)
			continue
		}
		s.forgetDirUsage(oldest.path)
		result.RemovedDirs++
		result.RemovedBytes += oldest.bytes
		total -= oldest.bytes
	}
	for _, item := range remaining {
		result.RemainedBytes += item.bytes
		result.RemainedFiles += item.files
	}
	s.usageMu.Lock()
	s.usageBytes, s.usageFiles, s.usageAt = result.RemainedBytes, result.RemainedFiles, now
	s.usageMu.Unlock()
	return result, firstErr
}

type dirUsageEntry struct{ bytes, files int64 }

// cachedDirUsage 返回目录占用。早于当前小时的目录不会再有新文件写入，结果可以缓存；
// 当前小时目录每次都重新统计。
func (s *store) cachedDirUsage(dir hourDir, currentHour time.Time) (int64, int64) {
	sealed := dir.start.Before(currentHour)
	if sealed {
		if value, ok := s.sealedUsage.Load(dir.path); ok {
			entry := value.(dirUsageEntry)
			return entry.bytes, entry.files
		}
	}
	bytes, files := dirUsage(dir.path)
	if sealed {
		s.sealedUsage.Store(dir.path, dirUsageEntry{bytes, files})
	}
	return bytes, files
}

func (s *store) forgetDirUsage(path string) { s.sealedUsage.Delete(path) }

// removeStaleTemp 清理崩溃遗留的临时文件。
func (s *store) removeStaleTemp(olderThan time.Duration) {
	dirs, _ := s.listHourDirs()
	cutoff := time.Now().Add(-olderThan)
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir.path)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !strings.HasPrefix(entry.Name(), ".tmp-") {
				continue
			}
			if info, err := entry.Info(); err == nil && info.ModTime().Before(cutoff) {
				_ = os.Remove(filepath.Join(dir.path, entry.Name()))
			}
		}
	}
}

// clearAll 清空全部记录（root 在状态面板中二次确认后触发）。
func (s *store) clearAll() (int64, error) {
	dirs, err := s.listHourDirs()
	if err != nil {
		return 0, err
	}
	var removed int64
	for _, dir := range dirs {
		bytes, _ := dirUsage(dir.path)
		if err := s.removeHourDir(dir); err != nil {
			return removed, fmt.Errorf("remove %s: %w", dir.path, err)
		}
		removed += bytes
	}
	s.sealedUsage.Range(func(key, _ any) bool { s.sealedUsage.Delete(key); return true })
	s.usageMu.Lock()
	s.usageBytes, s.usageFiles, s.usageAt = 0, 0, time.Now()
	s.usageMu.Unlock()
	return removed, nil
}

// usage 返回最近一次清理统计出的占用；尚未统计时现算一次。
func (s *store) usage() (bytes int64, files int64) {
	s.usageMu.Lock()
	if !s.usageAt.IsZero() {
		bytes, files = s.usageBytes, s.usageFiles
		s.usageMu.Unlock()
		return bytes, files
	}
	s.usageMu.Unlock()
	dirs, _ := s.listHourDirs()
	for _, dir := range dirs {
		b, f := dirUsage(dir.path)
		bytes += b
		files += f
	}
	s.usageMu.Lock()
	s.usageBytes, s.usageFiles, s.usageAt = bytes, files, time.Now()
	s.usageMu.Unlock()
	return bytes, files
}

// oldestRecordTime 返回最早一个小时目录的起始时间；没有记录时返回零值。
func (s *store) oldestRecordTime() time.Time {
	dirs, _ := s.listHourDirs()
	if len(dirs) == 0 {
		return time.Time{}
	}
	return dirs[0].start
}
