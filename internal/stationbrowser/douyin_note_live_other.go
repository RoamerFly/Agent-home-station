//go:build !windows

package stationbrowser

import "context"

func ReadDouyinNoteLivePhotos(context.Context, string, string, int, func() error) ([]string, error) {
	return nil, ErrBrowserUnavailable
}
