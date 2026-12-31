//go:build !windows

package dm

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func cacheStat(_ string, info os.FileInfo) (cacheStatInfo, error) {
	st := info.Sys().(*syscall.Stat_t)
	return cacheStatInfo{disk: uint64(st.Dev), node: uint64(st.Ino), links: uint64(st.Nlink), bytes: int64(st.Blocks) * 512}, nil
}

func cacheFree(path string) (uint64, error) {
	var fs unix.Statfs_t
	err := unix.Statfs(path, &fs)
	return uint64(fs.Bavail) * uint64(fs.Bsize), err
}
