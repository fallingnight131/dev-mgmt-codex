package dm

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Ask NTFS for the file index, number of names and allocation size. File
// length alone counts pnpm hard links repeatedly and inflates sparse files.
func cacheStat(path string, _ os.FileInfo) (cacheStatInfo, error) {
	var s cacheStatInfo
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return s, e
	}
	h, e := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return s, e
	}
	defer windows.CloseHandle(h)
	var b windows.ByHandleFileInformation
	if e = windows.GetFileInformationByHandle(h, &b); e != nil {
		return s, e
	}
	if b.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return s, errors.New("缓存包含重解析点")
	}
	var standard struct {
		Alloc, Size              int64
		Links                    uint32
		DeletePending, Directory byte
		_                        [2]byte
	}
	if e = windows.GetFileInformationByHandleEx(h, windows.FileStandardInfo, (*byte)(unsafe.Pointer(&standard)), uint32(unsafe.Sizeof(standard))); e != nil {
		return s, e
	}
	s = cacheStatInfo{uint64(b.VolumeSerialNumber), uint64(b.FileIndexHigh)<<32 | uint64(b.FileIndexLow), uint64(standard.Links), standard.Alloc}
	return s, nil
}

func cacheFree(path string) (uint64, error) {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return 0, e
	}
	var available uint64
	e = windows.GetDiskFreeSpaceEx(p, &available, nil, nil)
	return available, e
}
