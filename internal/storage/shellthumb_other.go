//go:build !windows

package storage

import (
	"errors"
	"image"
)

func DecodeShellThumbnail(filePath string, maxSide int) (*image.NRGBA, string, error) {
	return nil, "", errors.New("当前平台暂不支持系统缩略图预览")
}
