package rhyax

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
)

const MaxUpload = 12 << 20

// Store media separately; state snapshots and Git never carry base64 payloads.
func (e *Engine) storeImages(items []string) ([]string, error) {
	if len(items) > 4 {
		return nil, errors.New("每次最多附加 4 张图片")
	}
	var ids []string
	size := 0
	for _, item := range items {
		header, data, ok := strings.Cut(item, ",")
		if !ok || header != "data:image/jpeg;base64" && header != "data:image/png;base64" {
			return nil, errors.New("需要 PNG 或 JPEG 图片")
		}
		raw, err := base64.StdEncoding.DecodeString(data)
		size += len(raw)
		if err != nil || size > 8<<20 {
			return nil, errors.New("图片无效或总大小超过 8 MiB")
		}
		cfg, kind, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil || cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > 16000000 || header != "data:image/"+kind+";base64" {
			return nil, errors.New("图片尺寸或格式无效")
		}
		if _, _, err = image.Decode(bytes.NewReader(raw)); err != nil {
			return nil, errors.New("图片损坏")
		}
		id := fmt.Sprintf("%x.%s", sha256.Sum256(raw), kind)
		if err = save(filepath.Join(e.media, id), raw); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func (e *Engine) Image(id string) ([]byte, string, error) {
	hash, ext, _ := strings.Cut(id, ".")
	if _, err := hex.DecodeString(hash); err != nil || len(hash) != 64 || (ext != "png" && ext != "jpeg") {
		return nil, "", os.ErrNotExist
	}
	b, err := os.ReadFile(filepath.Join(e.media, id))
	return b, "image/" + ext, err
}
func (e *Engine) imageURLs(ids []string) ([]string, error) {
	var urls []string
	for _, id := range ids {
		b, mime, err := e.Image(id)
		if err != nil {
			return nil, errors.New("找不到原始附件，请重新上传")
		}
		urls = append(urls, "data:"+mime+";base64,"+base64.StdEncoding.EncodeToString(b))
	}
	return urls, nil
}
