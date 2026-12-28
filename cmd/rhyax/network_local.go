//go:build !mesh

package main

import (
	"errors"
)

func (s *station) connect(dir, addr string) error {
	return errors.New("请使用 scripts/with-mesh.ps1 build 编译启用 P2 的版本")
}

func savedStation(string) (string, error) {
	return "", errors.New("自动入网需要启用 mesh 构建")
}
func enrollIdentity(dir, mode string, raw []byte) (string, error) { return savedStation(dir) }
