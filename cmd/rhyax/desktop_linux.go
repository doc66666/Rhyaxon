//go:build mesh && client

package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (c *localClient) desktop(args []string) error {
	if len(args) > 1 || len(args) == 1 && args[0] != "--self-check" {
		return errors.New("用法  rhyaxon gui [--self-check]")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	helper := filepath.Join(filepath.Dir(exe), "rhyaxon-window")
	if _, err = os.Stat(helper); err != nil {
		return errors.New("未找到桌面组件，请安装 Desktop 包，或在终端运行 rhyaxon tui")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer l.Close()
	addr := l.Addr().String()
	launch, secret := rand.Text(), rand.Text()
	session := &http.Server{Handler: c.windowHandler(addr, launch, secret, helper), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute}
	go session.Serve(l)
	defer session.Close()
	cmd := exec.Command(helper, args...)
	// No credentials in argv, environment, browser history, or a shared profile.
	cmd.Stdin = strings.NewReader("http://" + addr + "/\n" + launch + "\n")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("桌面窗口启动失败，请检查 GTK 3、WebKitGTK 4.1 和显示环境（%w）", err)
	}
	return nil
}

func (c *localClient) windowHandler(addr, launch, secret, helper string) http.Handler {
	proxy := &httputil.ReverseProxy{
		Transport: c.http.Transport,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host = "http", "localhost"
			r.Out.Header.Del("Cookie")
			r.Out.Header.Del("X-Rhyaxon-Window")
		},
	}
	return localOnly(addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The native window uses an ephemeral WebKit context, unique to this
		// process. No other local browser gets a cookie simply by visiting /.
		cookie, _ := r.Cookie("rhyaxon-window")
		if r.URL.Path == "/" && r.Method == "GET" && r.Header.Get("X-Rhyaxon-Window") == launch {
			http.SetCookie(w, &http.Cookie{Name: "rhyaxon-window", Value: secret, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		} else if cookie == nil || cookie.Value != secret {
			http.Error(w, "请从潮生客户端打开", 403)
			return
		}
		if r.URL.Path == "/_desktop" {
			if r.Method != "POST" || r.Header.Get("Origin") != "http://"+addr || r.Header.Get("Content-Type") != "application/json" {
				http.Error(w, "仅限当前窗口", 403)
				return
			}
			var q string
			if json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&q) != nil {
				http.Error(w, "无效操作", 400)
				return
			}
			data, err := c.fileAction(q, helper)
			if err != nil {
				http.Error(w, "无法打开，请检查文件位置和桌面应用", 400)
				return
			}
			respond(w, data, nil)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
}

var editors = []string{"code", "cursor", "zed", "idea", "pycharm"}

func (c *localClient) fileAction(q, helper string) (any, error) {
	op, id, _ := strings.Cut(q, ":")
	switch op {
	case "list-viewers":
		var apps []string
		for _, app := range editors {
			if _, err := exec.LookPath(app); err == nil {
				apps = append(apps, app)
			}
		}
		return map[string]any{"type": "viewers", "apps": apps}, nil
	case "choose-workspace":
		b, err := exec.Command(helper, "--folder", id).Output()
		if err != nil || len(b) == 0 {
			return nil, err
		}
		return map[string]string{"type": "workspace-picked", "path": string(b)}, nil
	}
	app := ""
	if op == "open-with" {
		app, id, _ = strings.Cut(id, ":")
	}
	var state timeline
	if err := c.call("/api/state", nil, &state); err != nil {
		return nil, err
	}
	// Accept an opaque result handle, never a command or path from the page.
	for _, file := range state.Deliveries {
		if file.ID != id || id == "" {
			continue
		}
		path := file.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(state.Workspace, path)
		}
		if _, err := os.Stat(path); err != nil {
			return nil, err
		}
		switch op {
		case "open-output":
			return nil, exec.Command("gio", "open", path).Run()
		case "locate-output":
			return nil, exec.Command("gio", "open", filepath.Dir(path)).Run()
		case "open-with":
			if app == "choose" {
				return nil, exec.Command(helper, "--choose", path).Run()
			}
			for _, editor := range editors {
				if app == editor {
					cmd := exec.Command(editor, path)
					if err := cmd.Start(); err != nil {
						return nil, err
					}
					go cmd.Wait()
					return nil, nil
				}
			}
		}
	}
	return nil, errors.New("找不到成果或应用")
}
