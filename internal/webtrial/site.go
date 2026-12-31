// Package webtrial serves and checks immutable static project snapshots on
// their own loopback origins. It never mounts a workspace or the client API.
package webtrial

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

type Config struct {
	Entry string `json:"entry"`
	Mount string `json:"mount"`
}

type Site struct {
	Config
	Origin, URL string
	server      *http.Server
}

func (s *Site) Close() {
	if s != nil {
		_ = s.server.Close()
	}
}

func Deploy(files map[string]string, config Config) (*Site, error) {
	config.Entry = strings.TrimPrefix(config.Entry, "./")
	if _, ok := files[config.Entry]; !ok || !fs.ValidPath(config.Entry) || !IsPage(config.Entry) {
		return nil, errors.New("请指定交付文件中的 HTML 入口")
	}
	raw := strings.Trim(config.Mount, "/")
	config.Mount = "/"
	if raw != "" {
		if !fs.ValidPath(raw) || raw == "." || strings.ContainsAny(raw, "\\?#%:\r\n") {
			return nil, errors.New("站点挂载点需要相对 URL 路径")
		}
		config.Mount += raw + "/"
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	host := listener.Addr().String()
	s := &Site{Config: config, Origin: "http://" + host}
	route := config.Mount
	if path.Base(config.Entry) != "index.html" {
		route += path.Base(config.Entry)
	}
	s.URL = s.Origin + (&url.URL{Path: route}).EscapedPath()
	dir := path.Dir(config.Entry)
	snapshot := maps.Clone(files)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host || (r.Method != "GET" && r.Method != "HEAD") {
			http.NotFound(w, r)
			return
		}
		if config.Mount != "/" && r.URL.Path == strings.TrimSuffix(config.Mount, "/") {
			dest := url.URL{Path: config.Mount, RawQuery: r.URL.RawQuery}
			http.Redirect(w, r, dest.String(), http.StatusPermanentRedirect)
			return
		}
		if !strings.HasPrefix(r.URL.Path, config.Mount) {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, config.Mount)
		if name == "" || strings.HasSuffix(name, "/") {
			name += "index.html"
		}
		if !fs.ValidPath(name) || strings.Contains(name, "\\") {
			http.NotFound(w, r)
			return
		}
		body, exists := snapshot[path.Join(dir, name)]
		if !exists {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-same-origin allow-forms; default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; object-src 'none'; frame-ancestors 'none'; frame-src 'none'; worker-src 'none'; form-action 'self'; base-uri 'self'")
		ext := strings.ToLower(path.Ext(name))
		typ := mime.TypeByExtension(ext)
		switch ext {
		case ".html", ".htm":
			typ = "text/html; charset=utf-8"
		case ".js", ".mjs":
			typ = "text/javascript; charset=utf-8"
		case ".css":
			typ = "text/css; charset=utf-8"
		case ".json":
			typ = "application/json"
		}
		if typ == "" {
			typ = "application/octet-stream"
		}
		w.Header().Set("Content-Type", typ)
		http.ServeContent(w, r, name, time.Time{}, strings.NewReader(body))
	})
	s.server = &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	go s.server.Serve(listener)
	return s, nil
}

func IsPage(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm":
		return true
	}
	return false
}

// Check that a restored listener serves precisely the accepted entry.
func (s *Site) Ready(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, "HEAD", s.URL, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("站点入口没有正常响应")
	}
	return nil
}
