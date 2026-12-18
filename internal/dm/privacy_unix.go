//go:build !windows

package dm

import "os"

func privateAccess(path string, dir bool) error {
	if dir {
		return os.Chmod(path, 0700)
	}
	return os.Chmod(path, 0600)
}
