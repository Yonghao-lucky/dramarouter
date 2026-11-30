package requestrecord

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/setting/request_record_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 与 common.NewRequestId 同形：UTC 时间(14)+纳秒(9)+8 位前缀+8 位随机。
const idNov27Hour10 = "202611271013166603297948268d9d6dnBO8PvH"

func TestValidRequestID(t *testing.T) {
	assert.True(t, ValidRequestID(idNov27Hour10))
	for _, bad := range []string{
		"", "short", "../../etc/passwd",
		idNov27Hour10 + "/x", idNov27Hour10 + ".json", idNov27Hour10[:38],
		"2026112710131666032979482" + "68d9d6dnBO8PvH" + "\x00\x00",
		"20261127101316660329794826%2e%2e%2f9d6dnBO8P",
	} {
		assert.False(t, ValidRequestID(bad), "must reject %q", bad)
	}
}

func TestStorePathIsDerivedFromRequestID(t *testing.T) {
	s := newStore(t.TempDir())
	path, err := s.pathFor(idNov27Hour10)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(s.root, "20261127", "10", idNov27Hour10+".json.gz"), path)

	_, err = s.pathFor("../../x")
	assert.Error(t, err, "path traversal must be rejected before any path is built")
}

func TestStoreWriteReadRoundTrip(t *testing.T) {
	s := newStore(t.TempDir())
	payload := []byte(`{"overview":{"request_id":"` + idNov27Hour10 + `"}}`)
	require.NoError(t, s.write(idNov27Hour10, payload))

	got, err := s.read(idNov27Hour10)
	require.NoError(t, err)
	assert.Equal(t, payload, got)

	entries, err := os.ReadDir(filepath.Join(s.root, "20261127", "10"))
	require.NoError(t, err)
	require.Len(t, entries, 1, "no temp file may be left behind")
	assert.Equal(t, idNov27Hour10+".json.gz", entries[0].Name())
}

func TestStoreReadMissingReturnsNotFound(t *testing.T) {
	s := newStore(t.TempDir())
	_, err := s.read(idNov27Hour10)
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestStoreRejectsInvalidIDOnWrite(t *testing.T) {
	s := newStore(t.TempDir())
	assert.Error(t, s.write("../escape", []byte("x")))
	entries, _ := os.ReadDir(s.root)
	assert.Empty(t, entries)
}

func idAt(ts time.Time, suffix string) string {
	return ts.UTC().Format("20060102150405") + "123456789" + "abcd1234" + suffix
}

// seedHour 写入 count 条记录。内容用随机字节：全零数据经 gzip 后只剩几十字节，
// 会让容量相关的断言失去意义。
func seedHour(t *testing.T, s *store, hour time.Time, count int, size int) {
	t.Helper()
	for i := 0; i < count; i++ {
		id := idAt(hour.Add(time.Duration(i)*time.Second), padRandom(i))
		data := make([]byte, size)
		_, err := rand.Read(data)
		require.NoError(t, err)
		require.NoError(t, s.write(id, data))
	}
}

func padRandom(i int) string {
	const letters = "ABCDEFGH"
	return string([]byte{letters[i%8], letters[(i/8)%8], letters[(i/64)%8], letters[(i/512)%8], 'x', 'y', 'z', 'q'})
}

func TestPruneRemovesExpiredHoursKeepsRecent(t *testing.T) {
	s := newStore(t.TempDir())
	now := time.Date(2026, 11, 27, 12, 30, 0, 0, time.UTC)
	seedHour(t, s, now.Add(-10*24*time.Hour), 2, 64)
	seedHour(t, s, now.Add(-8*24*time.Hour), 2, 64)
	seedHour(t, s, now.Add(-2*time.Hour), 3, 64)
	seedHour(t, s, now, 1, 64)

	result, err := s.prune(now, 7*24*time.Hour, 0)
	require.NoError(t, err)

	assert.Equal(t, 2, result.RemovedDirs)
	assert.EqualValues(t, 4, result.RemainedFiles)
	dirs, _ := s.listHourDirs()
	assert.Len(t, dirs, 2)
}

func TestPruneEnforcesTotalSizeFromOldestAndKeepsNewestHour(t *testing.T) {
	s := newStore(t.TempDir())
	now := time.Date(2026, 11, 27, 12, 30, 0, 0, time.UTC)
	for h := 5; h >= 0; h-- {
		seedHour(t, s, now.Add(-time.Duration(h)*time.Hour), 1, 10_000)
	}

	result, err := s.prune(now, 7*24*time.Hour, 25_000)
	require.NoError(t, err)

	dirs, _ := s.listHourDirs()
	require.NotEmpty(t, dirs)
	assert.Equal(t, now.Truncate(time.Hour), dirs[len(dirs)-1].start, "the newest hour is never evicted")
	assert.LessOrEqual(t, result.RemainedBytes, int64(25_000)+3_000, "total is brought down to about the limit")
	assert.Less(t, len(dirs), 6, "oldest hours were evicted")
	assert.Equal(t, now.Add(-time.Duration(len(dirs)-1)*time.Hour).Truncate(time.Hour), dirs[0].start, "eviction removes the oldest first, leaving a contiguous recent window")
}

func TestPruneNeverEvictsTheOnlyHour(t *testing.T) {
	s := newStore(t.TempDir())
	now := time.Date(2026, 11, 27, 12, 30, 0, 0, time.UTC)
	seedHour(t, s, now, 3, 50_000)
	_, err := s.prune(now, 24*time.Hour, 1)
	require.NoError(t, err)
	dirs, _ := s.listHourDirs()
	assert.Len(t, dirs, 1, "a limit smaller than the current hour must not delete records being written right now")
}

func TestPruneOnMissingRootIsNoop(t *testing.T) {
	s := newStore(filepath.Join(t.TempDir(), "absent"))
	result, err := s.prune(time.Now(), time.Hour, 1)
	require.NoError(t, err)
	assert.Equal(t, 0, result.RemovedDirs)
}

func TestClearAllRemovesEverything(t *testing.T) {
	s := newStore(t.TempDir())
	now := time.Date(2026, 11, 27, 12, 30, 0, 0, time.UTC)
	seedHour(t, s, now, 2, 100)
	seedHour(t, s, now.Add(-30*time.Hour), 2, 100)

	removed, err := s.clearAll()
	require.NoError(t, err)
	assert.Greater(t, removed, int64(0))
	dirs, _ := s.listHourDirs()
	assert.Empty(t, dirs)
	bytes, files := s.usage()
	assert.EqualValues(t, 0, bytes+files)
}

func TestRemoveStaleTempOnlyRemovesOldTempFiles(t *testing.T) {
	s := newStore(t.TempDir())
	now := time.Now().UTC()
	require.NoError(t, s.write(idAt(now, "AAAAAAAA"), []byte("real")))
	dir := filepath.Join(s.root, now.Format("20060102"), now.Format("15"))
	stale := filepath.Join(dir, ".tmp-stale")
	fresh := filepath.Join(dir, ".tmp-fresh")
	require.NoError(t, os.WriteFile(stale, []byte("x"), 0o600))
	require.NoError(t, os.WriteFile(fresh, []byte("x"), 0o600))
	old := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(stale, old, old))

	s.removeStaleTemp(10 * time.Minute)

	_, err := os.Stat(stale)
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(fresh)
	assert.NoError(t, err, "a temp file that may still be written is kept")
	_, err = s.read(idAt(now, "AAAAAAAA"))
	assert.NoError(t, err)
}

// 一个目录删不掉不能让整个清理停摆：其余过期目录仍要被处理。
func TestPruneContinuesPastAFailingDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission-based failure cannot be simulated as root")
	}
	s := newStore(t.TempDir())
	now := time.Date(2026, 11, 27, 12, 30, 0, 0, time.UTC)
	seedHour(t, s, now.Add(-20*24*time.Hour), 1, 64)
	seedHour(t, s, now.Add(-19*24*time.Hour), 1, 64)
	dirs, _ := s.listHourDirs()
	require.Len(t, dirs, 2)
	locked := filepath.Dir(dirs[0].path)
	require.NoError(t, os.Chmod(locked, 0o500))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	_, err := s.prune(now, 7*24*time.Hour, 0)
	assert.Error(t, err, "the failure is reported")
	left, _ := s.listHourDirs()
	assert.Len(t, left, 1, "the directory that could be removed was removed despite the other one failing")
}

// 已封闭的小时目录大小被缓存：每分钟的清理不应随历史文件数重复 stat。
func TestPruneCachesSealedHourUsage(t *testing.T) {
	s := newStore(t.TempDir())
	now := time.Date(2026, 11, 27, 12, 30, 0, 0, time.UTC)
	seedHour(t, s, now.Add(-3*time.Hour), 2, 128)
	_, err := s.prune(now, 7*24*time.Hour, 1<<40)
	require.NoError(t, err)
	dirs, _ := s.listHourDirs()
	require.Len(t, dirs, 1)
	_, cached := s.sealedUsage.Load(dirs[0].path)
	assert.True(t, cached, "a sealed hour's size is cached after the first pass")

	_, err = s.prune(now, 7*24*time.Hour, 1<<40)
	require.NoError(t, err)
	_, cached = s.sealedUsage.Load(dirs[0].path)
	assert.True(t, cached)
}

// 单个小时内写入量就超过上限：当前小时不能被淘汰，改为暂停写入，清理腾出空间后恢复。
func TestWritesPauseWhenStorageCapIsReached(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) {})
	m.persist(&Record{Overview: Overview{RequestID: idAt(time.Now(), "ABCDEFGH")}, ClientRequest: ClientRequest{Body: Body{Text: strings.Repeat("r", 4096)}}})
	m.store.usageMu.Lock()
	m.store.usageAt = time.Time{}
	m.store.usageMu.Unlock()

	m.enforceCurrentHourCap(1)
	assert.False(t, m.writesAllowed(), "usage is at or above the cap, so new records are paused rather than evicting the hour being written")
	assert.True(t, m.store.paused.Load())

	m.enforceCurrentHourCap(1 << 40)
	assert.True(t, m.writesAllowed())
}
