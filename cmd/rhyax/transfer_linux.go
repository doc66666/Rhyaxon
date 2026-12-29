//go:build mesh && client

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/bridge"
)

func (t *terminal) files(op, arg string, raw bool) error {
	peer, rest, _ := strings.Cut(arg, " ")
	if peer == "" {
		return errors.New("请用 network 查看节点 ID")
	}
	if op == "share" {
		file, err := os.Open(rest)
		if err != nil {
			return err
		}
		defer file.Close()
		st, err := file.Stat()
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() || st.Size() > bridge.MaxFile {
			return errors.New("请选取不超过 64 MiB 的普通文件")
		}
		q := url.Values{"peer": {peer}, "name": {filepath.Base(rest)}}
		res, err := t.http.Post("http://localhost/api/station/file?"+q.Encode(), "application/octet-stream", file)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return errors.New("共享失败，请检查节点 ID 和配对状态")
		}
		var share bridge.Share
		if err = json.NewDecoder(res.Body).Decode(&share); err != nil {
			return err
		}
		t.print("%s\n", terminalText(share.ID))
		return nil
	}
	var shares []bridge.Share
	if err := t.call("/api/station", map[string]string{"op": "list", "peer": peer}, &shares); err != nil {
		return err
	}
	id, dest, _ := strings.Cut(rest, " ")
	if op == "fetch" && (id == "" || dest == "") {
		return errors.New("用法  fetch 节点ID 文件ID 保存路径")
	}
	files := []bridge.Share{}
	for _, s := range shares {
		if s.Artifact == nil || s.Kind != "file" {
			continue
		}
		if op == "fetch" && id == s.ID {
			return t.receive(peer, s, dest)
		}
		files = append(files, s)
	}
	if op == "fetch" {
		return errors.New("未找到该文件，请刷新 inbox")
	}
	if raw {
		return json.NewEncoder(t.out).Encode(files)
	}
	if len(files) == 0 {
		t.print("  暂无共享文件\n")
	}
	for _, s := range files {
		t.print("  %s  %s   %d B\n", terminalText(s.ID), terminalText(s.FileName), s.Artifact.Bytes)
	}
	return nil
}

func (t *terminal) receive(peer string, s bridge.Share, dest string) error {
	data, err := json.Marshal(map[string]any{"op": "receive", "peer": peer, "share": s})
	if err != nil {
		return err
	}
	res, err := t.http.Post("http://localhost/api/station", "application/json", bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("接收失败，请检查共享状态")
	}
	return t.storeDownload(dest, res.Body, s.Artifact.Bytes, s.Artifact.SHA256)
}

func (t *terminal) storeDownload(dest string, src io.Reader, size int64, digest string) error {
	// Choose the destination on this side. A remote filename is display only.
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		return errors.New("目标已存在或无法访问，请指定新文件名")
	}
	f, err := os.CreateTemp(filepath.Dir(dest), ".rhyaxon-download-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(src, bridge.MaxFile+1))
	if err != nil {
		return err
	}
	if n != size || !strings.EqualFold(fmt.Sprintf("%x", hash.Sum(nil)), digest) {
		return errors.New("文件校验失败，未写入目标")
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Link(f.Name(), dest); err != nil {
		return err
	}
	t.print("  %s   %d B\n", terminalText(dest), n)
	return nil
}
