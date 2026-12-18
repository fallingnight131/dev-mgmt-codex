//go:build !darwin && !windows && !linux

package dm

import "errors"

func renameNew(from, to string) error {
	return errors.New("当前平台不支持防覆盖移动")
}
