//go:build windows

package requestrecord

// Windows 不做磁盘剩余空间保护：返回 ok=false 时调用方跳过该检查。
func diskSpace(path string) (total uint64, free uint64, ok bool) {
	return 0, 0, false
}
