//go:build !windows

package station

import "errors"

func selectInExplorer(string) error {
	return errors.New("当前平台不支持文件资源管理器")
}
