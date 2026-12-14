//go:build !windows

package rpc

import "golang.org/x/sys/unix"

// diskSpaceInfo returns total/free bytes for a filesystem path.
//
// GWSRV-BROWSE-20261203：网关代下部署（Linux）需要真实的磁盘容量——此前本函数
// 仅返回零值（WebUI 目录选择器在非 Windows 上从未触达磁盘枚举，listDir 的
// A:\…Z:\ 循环全部 Stat 失败 → 空列表）。改为 statfs 实现后，xdownload.listDir
// 的空路径分支可在 Linux 返回根文件系统/数据盘容量。任一值失败保持零/空，
// 与 Windows 分支的容错行为一致。
func diskSpaceInfo(path string) (total, free uint64, label string) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, ""
	}
	bs := uint64(st.Bsize)
	total = uint64(st.Blocks) * bs
	free = uint64(st.Bavail) * bs
	return total, free, label
}

// DiskFree 导出只读容量查询（cmd/XDownload 的 /admin/status 端点用）：
// 返回 path 所在文件系统 total/free 字节；查询失败返回 0。
func DiskFree(path string) (total, free uint64) {
	total, free, _ = diskSpaceInfo(path)
	return total, free
}
