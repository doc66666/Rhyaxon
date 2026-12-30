//go:build !windows && !linux

package main

import "errors"

const canSaveProvider = false

func sealProvider([]byte, bool) ([]byte, error) {
	return nil, errors.New("当前平台仅支持本次使用")
}
