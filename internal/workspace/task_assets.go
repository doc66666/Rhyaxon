package workspace

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// All names here are relative to one fresh invocation's home. No host path is
// ever passed to the process. Inputs are expendable, even when a script edits them.
func assetPath(p string) bool {
	if !fs.ValidPath(p) || !filepath.IsLocal(p) || strings.Contains(p, "\\") {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if !validPart(part) {
			return false
		}
	}
	return true
}
func (m TaskMounts) transient(p string) bool {
	for k := range m.Inputs {
		dir, _, ok := strings.Cut(k, "/")
		if strings.EqualFold(k, p) || ok && strings.HasPrefix(strings.ToLower(p), strings.ToLower(dir)+"/") {
			return true
		}
	}
	return false
}
func (m TaskMounts) prepareAssets(tmp string, before map[string][32]byte) error {
	if len(m.Inputs)+len(m.Outputs)+len(m.Images) == 0 {
		return nil
	}
	if m.Review || len(m.Modules) > 0 || len(m.Images) > 4 {
		return errors.New("本次任务不支持此文件数量或挂载方式")
	}
	for name, data := range m.Inputs {
		if !assetPath(name) || len(data) > AssetLimit || credential.Match(data) {
			return errors.New("输入路径无效、疑似凭据或单个文件超过 64 MiB")
		}
		dest := "tasks/" + m.Home + "/" + name
		if _, err := os.Lstat(filepath.Join(tmp, dest)); !errors.Is(err, fs.ErrNotExist) {
			return errors.New("任务已有同名输入，请换名")
		}
		if err := writeStage(tmp, dest, data); err != nil {
			return err
		}
	}
	for _, p := range m.Outputs {
		if !assetPath(p) || m.transient(p) {
			return errors.New("输出须是任务内独立文件，不能覆盖输入目录")
		}
	}
	for _, p := range m.Images {
		if !assetPath(p) {
			return errors.New("图片路径无效")
		}
	}
	return nil
}

func (m TaskMounts) collectAssets(work *Workspace, res *ShellResult, before map[string][32]byte) error {
	total := 0
	for _, p := range m.Images {
		b, err := work.Asset(m.Home + "/" + p)
		if err != nil {
			return fmt.Errorf("未取得图片 %s: %w", p, err)
		}
		total += len(b)
		cfg, kind, err := image.DecodeConfig(bytes.NewReader(b))
		if err != nil || kind != "png" && kind != "jpeg" || cfg.Width > 8192 || cfg.Height > 8192 || total > 8<<20 {
			return errors.New("请返回较小的 PNG 或 JPEG，合计至多 8 MiB")
		}
		res.Images = append(res.Images, "data:image/"+kind+";base64,"+base64.StdEncoding.EncodeToString(b))
	}
	for _, p := range m.Outputs {
		full := m.Home + "/" + p
		b, err := work.Asset(full)
		if err != nil {
			return fmt.Errorf("未取得输出 %s: %w", p, err)
		}
		prev, exists := before[full]
		if exists && prev == sha256.Sum256(b) {
			continue
		}
		res.Edits = append(res.Edits, ShellEdit{Path: full, Raw: b, before: prev, existed: exists})
	}
	return nil
}
