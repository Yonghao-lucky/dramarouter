//go:build !windows

package requestrecord

import "golang.org/x/sys/unix"

// diskSpace 返回 path 所在文件系统的总量与可用字节数；ok 为 false 表示无法获取。
func diskSpace(path string) (total uint64, free uint64, ok bool) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, 0, false
	}
	bsize := uint64(stat.Bsize)
	return uint64(stat.Blocks) * bsize, uint64(stat.Bavail) * bsize, true
}
