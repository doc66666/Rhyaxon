//go:build mesh && client

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/doc66666/Rhyaxon/internal/bridge"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Bind every operation (including subsequent pages) to the selected pairing.
func (t *terminal) chatRequest(ctx context.Context, p localPeer, q url.Values, body io.Reader, content string) (io.ReadCloser, error) {
	q.Set("kind", "direct")
	q.Set("peer", p.Node)
	q.Set("epoch", p.ChatEpoch)
	req, e := http.NewRequestWithContext(ctx, "POST", "http://localhost/api/chat?"+q.Encode(), body)
	if e != nil {
		return nil, e
	}
	req.Header.Set("X-Rhyaxon-Chat", "1")
	if content != "" {
		req.Header.Set("Content-Type", content)
	}
	res, e := t.http.Do(req)
	if e != nil {
		return nil, e
	}
	if res.StatusCode != 200 {
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return nil, fmt.Errorf("私聊失败 (%d) %s", res.StatusCode, terminalText(string(b)))
	}
	return res.Body, nil
}

func (t *terminal) privateChat(p localPeer, op, arg string, raw bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if op == "attach" || op == "dm" && arg != "" {
		if raw {
			return errors.New("发送私聊无需 --json")
		}
		if arg == "" {
			return errors.New("请填写文件路径")
		}
		var f *os.File
		if op == "attach" {
			var err error
			f, err = os.Open(arg)
			if err != nil {
				return err
			}
			defer f.Close()
			info, e := f.Stat()
			if e != nil {
				return e
			}
			if !info.Mode().IsRegular() || info.Size() > bridge.MaxFile {
				return errors.New("请指定传输预算内的普通文件")
			}
		}
		r, w := io.Pipe()
		defer r.Close()
		m := multipart.NewWriter(w)
		mime := m.FormDataContentType()
		go func() {
			var e error
			if f != nil {
				var part io.Writer
				part, e = m.CreateFormFile("file", filepath.Base(arg))
				if e == nil {
					_, e = io.Copy(part, io.LimitReader(f, bridge.MaxFile+1))
				}
			} else {
				e = m.WriteField("text", arg)
			}
			if e == nil {
				e = m.Close()
			}
			w.CloseWithError(e)
		}()
		body, e := t.chatRequest(ctx, p, url.Values{"op": {"send"}, "id": {rand.Text()}}, r, mime)
		if e != nil {
			return e
		}
		defer body.Close()
		var ok bool
		if e = json.NewDecoder(body).Decode(&ok); e != nil {
			return e
		}
		if !ok {
			return errors.New("未确认发送状态，请查看私聊记录")
		}
		t.print("  已提交，使用 dm 查看送达状态\n")
		return nil
	}
	id, dest, _ := strings.Cut(arg, " ")
	if op == "save" && (id == "" || dest == "") {
		return errors.New("用法  save 联系人ID 附件ID 目标文件")
	}
	before := 0
	for {
		body, e := t.chatRequest(ctx, p, url.Values{"op": {"history"}, "before": {strconv.Itoa(before)}}, nil, "")
		if e != nil {
			return e
		}
		var page chatPage
		e = json.NewDecoder(body).Decode(&page)
		body.Close()
		if e != nil {
			return e
		}
		if op == "dm" && raw {
			return json.NewEncoder(t.out).Encode(page)
		}
		for _, entry := range page.Items {
			if op == "dm" {
				who := "对方"
				if entry.Mine {
					who = "我"
				}
				t.print("  %s   %s   %s\n  %s\n", time.UnixMilli(entry.At).Format("01-02 15:04"), who, terminalText(entry.State), terminalText(entry.Text))
			}
			for _, a := range entry.Attachments {
				if op == "dm" {
					t.print("    %s  %d B  %s\n", terminalText(a.Name), a.Bytes, terminalText(a.ID))
					continue
				}
				if entry.Mine || a.ID != id {
					continue
				}
				data, e := t.chatRequest(ctx, p, url.Values{"op": {"file"}, "id": {id}, "mine": {"false"}}, nil, "")
				if e != nil {
					return e
				}
				defer data.Close()
				return t.storeDownload(dest, data, a.Bytes, a.Digest)
			}
		}
		if op == "dm" {
			if len(page.Items) == 0 {
				t.print("  暂无私聊消息\n")
			}
			return nil
		}
		if page.Before <= 0 || before > 0 && page.Before >= before {
			return errors.New("未找到该联系人发来的附件")
		}
		before = page.Before
	}
}
