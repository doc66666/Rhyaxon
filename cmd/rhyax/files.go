package main

import (
	"errors"
	"net/http"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func mountFiles(mux *http.ServeMux, e *rhyax.Engine) {
	mux.HandleFunc("GET /api/project-preview/{id}", projectPreview(e))
	mux.HandleFunc("GET /api/outputs/{id}", func(w http.ResponseWriter, r *http.Request) {
		data, err := e.Delivery(r.PathValue("id"))
		if err != nil {
			http.Error(w, "成果不存在、已修改或工作目录已变化", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment")
		w.Write(data)
	})
	mux.HandleFunc("POST /api/attachments", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/octet-stream" {
			http.Error(w, "binary required", 415)
			return
		}
		src := http.MaxBytesReader(w, r.Body, bridge.MaxFile)
		path, err := e.ImportAttachment(r.URL.Query().Get("root"), r.URL.Query().Get("name"), src)
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			http.Error(w, "附件读取失败，单个文件最大 64 MiB", 413)
			return
		}
		if err != nil {
			http.Error(w, "无法保存附件，请检查文件名与工作目录", 400)
			return
		}
		respond(w, map[string]string{"path": path}, nil)
	})
}
