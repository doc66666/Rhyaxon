package workspace

import (
	"errors"
	"io"
	"io/fs"
)

// Same per-file ceiling as the loopback upload handler. Paths remain available to local commands above it.
const AssetLimit = 64 << 20

func (w *Workspace) Asset(name string) ([]byte, error) {
	p, err := w.clean(name, false)
	if err != nil {
		return nil, err
	}
	b, _, err := w.readBytes(p)
	return b, err
}
func (w *Workspace) readBytes(p string) ([]byte, fs.FileMode, error) {
	f, err := w.root.Open(p)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > AssetLimit {
		if err != nil {
			return nil, 0, err
		}
		if !st.Mode().IsRegular() {
			return nil, 0, errors.New("需要普通文件，目录请通过 inputs 传入")
		}
		return nil, 0, errors.New("文件超过 64 MiB，请使用本机脚本分段处理")
	}
	b, err := io.ReadAll(io.LimitReader(f, AssetLimit+1))
	if err != nil || len(b) > AssetLimit {
		return nil, 0, errors.New("文件过大或读取失败")
	}
	return b, st.Mode().Perm(), nil
}
