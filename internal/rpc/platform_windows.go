//go:build windows

package rpc

import "golang.org/x/sys/windows"

// diskSpaceInfo returns total/free bytes and the volume label for a drive
// root such as `C:\`. Each value stays zero/empty if its Win32 call fails,
// matching the inline behaviour the xdownload.listDir handler had before the
// platform split.
func diskSpaceInfo(drive string) (total, free uint64, label string) {
	pd, err := windows.UTF16PtrFromString(drive)
	if err != nil {
		return
	}
	var avail uint64
	if err := windows.GetDiskFreeSpaceEx(pd, &free, &total, &avail); err != nil {
		total, free = 0, 0
	}
	buf := make([]uint16, 300)
	var serial, maxlen, flags uint32
	if err := windows.GetVolumeInformation(pd, &buf[0], uint32(len(buf)), &serial, &maxlen, &flags, nil, 0); err == nil {
		label = windows.UTF16ToString(buf)
	}
	return
}

// DiskFree 导出只读容量查询（cmd/XDownload 的 /admin/status 端点用）：
// 返回 path 所在卷 total/free 字节；查询失败返回 0。
func DiskFree(path string) (total, free uint64) {
	total, free, _ = diskSpaceInfo(path)
	return total, free
}
