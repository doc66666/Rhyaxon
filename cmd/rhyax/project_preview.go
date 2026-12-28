package main

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"golang.org/x/net/html"
)

// Build a separate, opaque-origin document. Resolve dependencies exclusively
// through delivery IDs and their recorded digests. Never open paths from HTML.
func projectPreview(e *rhyax.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		entry, files := e.ProjectFiles(r.PathValue("id"))
		ext := strings.ToLower(path.Ext(entry.Path))
		if entry.ID == "" || (ext != ".html" && ext != ".htm") || r.Header.Get("Sec-Fetch-Dest") != "iframe" {
			http.NotFound(w, r)
			return
		}
		source, err := e.Delivery(entry.ID)
		if err != nil || len(source) > 2<<20 {
			http.Error(w, "项目文件已变化，请重新打开", 409)
			return
		}
		doc, err := html.Parse(bytes.NewReader(source))
		if err != nil {
			http.Error(w, "无法预览 HTML", 422)
			return
		}
		paths := map[string]string{}
		clean := func(p string) string { return path.Clean(strings.ReplaceAll(p, "\\", "/")) }
		for _, f := range files {
			paths[clean(f.Path)] = f.ID
		}
		root := path.Dir(clean(entry.Path))
		budget := 8 << 20
		resources := 0
		for n := range doc.Descendants() {
			if n.Type != html.ElementNode {
				continue
			}
			if n.Data == "meta" || n.Data == "base" {
				n.Attr = nil
				continue
			}
			for i, a := range n.Attr {
				if a.Key == "href" && n.Data == "a" && !strings.HasPrefix(a.Val, "#") {
					n.Attr[i].Val = "#"
					continue
				}
				if (n.Data != "link" || a.Key != "href") && ((n.Data != "script" && n.Data != "img") || a.Key != "src") {
					continue
				}
				n.Attr[i].Val = ""
				ref, err := url.Parse(a.Val)
				if err != nil || ref.IsAbs() || ref.Host != "" || resources >= 64 || budget <= 0 {
					continue
				}
				name := path.Join(root, strings.TrimLeft(ref.Path, "/"))
				kind := map[string]string{".css": "text/css", ".js": "text/javascript", ".mjs": "text/javascript", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp"}[strings.ToLower(path.Ext(name))]
				id := paths[name]
				if id == "" || kind == "" || (n.Data == "script" && kind != "text/javascript") || (n.Data == "link" && kind != "text/css") || (n.Data == "img" && !strings.HasPrefix(kind, "image/")) {
					continue
				}
				resources++
				data, err := e.Delivery(id)
				if err != nil || len(data) > budget {
					continue
				}
				budget -= len(data)
				n.Attr[i].Val = "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data)
			}
		}
		w.Header().Set("Content-Security-Policy", "sandbox allow-scripts; default-src 'none'; script-src data: 'unsafe-inline'; style-src data: 'unsafe-inline'; img-src data:; connect-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = html.Render(w, doc)
	}
}
