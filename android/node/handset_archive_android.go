//go:build android && mesh

package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Previous phone dialogs are explicitly opened from local storage, never
// loaded into the new station, its model context, or the shared desk view.
func (h *handset) archive(req command) (any, error) {
	var q struct{ Archive, ID, File string }
	if len(req.Data) > 0 && decodeLocal(req.Data, &q) != nil {
		return nil, errors.New("历史记录参数无效")
	}
	h.boot.mu.Lock()
	defer h.boot.mu.Unlock()
	current := ""
	if s := h.hub.station.Load(); s != nil {
		current = mobileRef(s.host.Node)
	}
	if req.Action == "archives" {
		type entry struct {
			ID string `json:"id"`
			At int64  `json:"at"`
		}
		rows := []entry{}
		items, err := os.ReadDir(h.root)
		if err != nil {
			return nil, errors.New("未能读取手机对话目录")
		}
		for _, f := range items {
			name := f.Name()
			id := strings.TrimSuffix(strings.TrimPrefix(name, "chat-"), ".json")
			if name != "chat-"+id+".json" || id == current || !mobileMessageKey.MatchString(id) || !f.Type().IsRegular() {
				continue
			}
			if info, err := f.Info(); err == nil && info.Size() > 2 {
				rows = append(rows, entry{id, info.ModTime().UnixMilli()})
			}
		}
		slices.SortFunc(rows, func(a, b entry) int { return int(b.At - a.At) })
		return rows, nil
	}
	if !mobileMessageKey.MatchString(q.Archive) || q.Archive == current {
		return nil, errors.New("该段对话不可用")
	}
	path := filepath.Join(h.root, "chat-"+q.Archive+".json")
	if req.Action == "archiveFile" {
		return rhyax.ArchivedPreview(path, q.ID, q.File)
	}
	messages, index, err := rhyax.ArchivedMessages(path)
	if err != nil {
		return nil, errors.New("无法打开这段手机对话")
	}
	var out []mobileMessage
	for _, m := range messages {
		out = append(out, mobileMessage{ID: m.ID, Role: m.Role, At: m.At, Text: m.Text})
	}
	return map[string]any{"messages": out, "media": index}, nil
}
