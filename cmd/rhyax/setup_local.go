//go:build !mesh

package main

import (
	"errors"
	"net/http"
)

func setupNetwork(...any) (func(http.Handler) http.Handler, error) {
	return nil, errors.New("需要启用 mesh 的客户端")
}
