package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"

	mc "github.com/doc66666/Rhyaxon/internal/extensions/mcp"
)

var errPackage = errors.New("请指定完整的 npm 包版本，例如 @组织/包名@1.2.3")
var packageDir = regexp.MustCompile("^pkg-[0-9]+$")

func (b *extensionBook) clean(name string) {
	if !packageDir.MatchString(name) {
		return
	}
	root, err := os.OpenRoot(b.dir)
	if err == nil {
		defer root.Close()
		_ = root.RemoveAll(name)
	}
}

func (b *extensionBook) installPackage(ctx context.Context, address string) (string, error) {
	if err := os.MkdirAll(b.dir, 0700); err != nil {
		return "", errWrite
	}
	dir, err := os.MkdirTemp(b.dir, "pkg-")
	if err != nil {
		return "", errWrite
	}
	folder := filepath.Base(dir)
	if err = mc.InstallPackage(ctx, dir, address); err != nil {
		b.clean(folder)
		return "", errors.New("下载失败，请检查 Node.js、npm、网络和包版本。原服务未变更。")
	}
	return folder, nil
}
func (b *extensionBook) config(item installed) (mc.Config, error) {
	v := item.Spec
	cfg := mc.Config{ID: v.ID}
	switch v.Mode {
	case "stdio":
		cfg.Command = &mc.Command{Path: v.Address, Dir: v.Dir, Args: v.Args}
	case "http":
		cfg.Endpoint = v.Address
	case "npm":
		if !packageDir.MatchString(item.Folder) {
			return cfg, errSourceConfig
		}
		command, err := mc.PackageCommand(filepath.Join(b.dir, item.Folder), v.Address, v.Args)
		if err != nil {
			return cfg, errors.New("找不到已安装的 Node.js 服务入口，请核对运行环境或改用本机程序。")
		}
		cfg.Command = command
	default:
		return cfg, errSourceConfig
	}
	return cfg, nil
}
