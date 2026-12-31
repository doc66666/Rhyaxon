//go:build mesh && client

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// The packaged Linux client has one engine per profile. Only the private
// socket is listening when no desktop is attached. Legacy flag launches
// retain their explicit loopback endpoint.
func init() { platformCommand = linuxCommand }

type localClient struct {
	home string
	http *http.Client
}

func newLocalClient(dir string) *localClient {
	return &localClient{dir, &http.Client{
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", filepath.Join(dir, "control.sock"))
		}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *localClient) call(path string, in, out any) error {
	var data []byte
	var err error
	method := "GET"
	if in != nil {
		method = "POST"
		if data, err = json.Marshal(in); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://localhost"+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Rhyaxon-Local", "settings")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusConflict && res.Header.Get("X-Rhyaxon-Setup") == "required" {
		return errors.New("网络成员状态已变化，请用 members 查看当前子网，或用 setup 重新入网")
	}
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return errors.New(terminalText(strings.TrimSpace(string(b))))
	}
	if out == nil {
		_, err = io.Copy(io.Discard, res.Body)
		return err
	}
	return json.NewDecoder(res.Body).Decode(out)
}

func (c *localClient) serve(options []string) error {
	// Keep the user's preferred toolchain. The packaged Node is a fallback
	// for capability discovery and local work, scoped to this process.
	if exe, err := os.Executable(); err == nil {
		tools := filepath.Join(filepath.Dir(exe), "tools")
		if st, err := os.Stat(filepath.Join(tools, "node")); err == nil && st.Mode().IsRegular() {
			if err := os.Setenv("PATH", os.Getenv("PATH")+":"+tools); err != nil {
				return err
			}
		}
	}
	lock, err := os.OpenFile(filepath.Join(c.home, "service.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("当前账户已有潮生后台运行")
	}
	args := []string{"-setup-network", "-node", "auto", "-port", "0", "-mesh-listen", "lan", "-mesh-udp", "0.0.0.0:0", "-mesh-discovery", "239.255.48.31:47832"}
	if v6, e := net.ListenPacket("udp6", "[::]:0"); e == nil {
		v6.Close()
		args = append(args, "-mesh-udp6", "[::]:0")
	}
	return runServer(append(args, options...), func(ctx context.Context, l net.Listener, srv *http.Server) error {
		addr := l.Addr().String()
		l.Close()
		path := filepath.Join(c.home, "control.sock")
		if st, e := os.Lstat(path); e == nil {
			if st.Mode()&os.ModeSocket == 0 {
				return fmt.Errorf("已有同名文件 %s", path)
			}
			if e = os.Remove(path); e != nil {
				return e
			}
		}
		socket, e := net.Listen("unix", path)
		if e != nil {
			return e
		}
		defer socket.Close()
		if e = os.Chmod(path, 0600); e != nil {
			return e
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		handler := srv.Handler
		srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/shutdown" && r.Method == "POST" {
				w.WriteHeader(200)
				cancel()
				return
			}
			// Browser traffic has already passed the desktop origin check.
			r.Host = addr
			if r.Method == "POST" || r.Header.Get("Origin") != "" {
				r.Header.Set("Origin", "http://"+addr)
			}
			handler.ServeHTTP(w, r)
		})
		done := make(chan struct{})
		go func() {
			defer close(done)
			<-ctx.Done()
			deadline, stop := context.WithTimeout(context.Background(), 2*time.Second)
			defer stop()
			if srv.Shutdown(deadline) != nil {
				srv.Close()
			}
		}()
		fmt.Fprintln(os.Stderr, "潮生后台已启动 ·", path)
		err := srv.Serve(socket)
		cancel()
		<-done
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	})
}

func (c *localClient) online() bool {
	conn, err := net.DialTimeout("unix", filepath.Join(c.home, "control.sock"), time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// The shutdown response only acknowledges the request. The old socket can
// still accept a connection and state can still be flushing. The lifetime
// lock is released after runServer and all profile cleanup have returned.
func (c *localClient) waitStopped(ctx context.Context) error {
	f, err := os.Open(filepath.Join(c.home, "service.lock"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("后台仍在退出，请用 systemctl --user status rhyaxon 或查看 service.log 核对状态: %w", ctx.Err())
		case <-tick.C:
		}
	}
}

func (c *localClient) start(options []string) error {
	if c.online() {
		if len(options) != 0 {
			return errors.New("后台已运行。请停止后台再更改启动选项")
		}
		return nil
	}
	if _, err := exec.LookPath("git"); err != nil {
		return errors.New("缺少 Git，无法保存上下文。请通过软件包管理器安装 git 或使用潮生 .deb 安装包")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	logpath := filepath.Join(c.home, "service.log")
	log, err := os.OpenFile(logpath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(exe, append([]string{"serve"}, options...)...)
	cmd.Dir = c.home
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err = cmd.Start(); err != nil {
		return err
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	for i := 0; i < 400; i++ {
		if c.online() {
			return nil
		}
		select {
		case <-exited:
			// A parallel launch may have acquired the profile lock.
			if i > 15 {
				return fmt.Errorf("后台启动失败，请查看 %s", logpath)
			}
			time.Sleep(75 * time.Millisecond)
		case <-time.After(75 * time.Millisecond):
		}
	}
	return fmt.Errorf("后台尚未就绪，请查看 %s", logpath)
}

func linuxCommand(args []string) (bool, error) {
	if len(args) == 0 {
		args = []string{"tui"}
	}
	name := args[0]
	if name == "--version" || name == "version" {
		fmt.Println("rhyaxon 0.8.1-1")
		return true, nil
	}
	if name == "--help" || name == "help" || name == "-h" {
		fmt.Print(linuxHelp)
		return true, nil
	}
	if strings.HasPrefix(name, "-") {
		return false, nil
	}
	if name == "status" || name == "tasks" || name == "logs" {
		for _, a := range args[1:] {
			if strings.HasPrefix(strings.TrimLeft(a, "-"), "port") {
				return false, nil
			}
		}
	}
	dir, err := linuxHome()
	if err != nil {
		return true, err
	}
	c := newLocalClient(dir)
	defer c.http.CloseIdleConnections()
	var options []string
	if name == "serve" || name == "start" {
		options = args[1:]
		if len(options) > 0 {
			switch options[0] {
			case "-resume-committed=false", "-resume-committed=true", "--resume-committed=false", "--resume-committed=true":
			default:
				return true, errors.New("用法  rhyaxon " + name + " [--resume-committed=false]")
			}
			if len(options) > 1 {
				return true, errors.New("请只提供一个恢复选项")
			}
		}
	}
	switch name {
	case "serve":
		return true, c.serve(options)
	case "shutdown":
		if !c.online() {
			fmt.Println("潮生后台未运行")
			return true, nil
		}
		if err := c.call("/shutdown", struct{}{}, nil); err != nil {
			return true, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return true, c.waitStopped(ctx)
	case "status", "logs", "tasks":
		if !c.online() {
			if _, e := os.Stat(filepath.Join(dir, "service.lock")); os.IsNotExist(e) {
				return false, nil
			}
			return true, errors.New("后台未运行，使用 rhyaxon start 启动")
		}
	case "gui", "start", "tui", "setup", "model", "contacts", "contact", "dm", "attach", "save", "joint", "job", "jobs", "trust", "delegate", "accept", "decline", "members", "leave", "switch", "lighthouse", "remove", "retry", "chat", "send", "history", "pause", "resume", "cancel", "guide", "network", "invite", "results", "timers", "workspace", "flow", "coordinator", "project", "redo", "extend", "plan", "swarm", "limit", "transfers", "answer", "share", "inbox", "fetch":
	default:
		return true, errors.New("未知命令，使用 rhyaxon help 查看用法")
	}
	if name == "gui" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return true, errors.New("未检测到桌面会话，请在 SSH 中使用 rhyaxon tui")
	}
	if err = c.start(options); err != nil {
		return true, err
	}
	if name == "gui" {
		return true, c.desktop(args[1:])
	}
	if name == "start" {
		fmt.Println("潮生后台已就绪")
		return true, nil
	}
	t := newTerminal(c, os.Stdin, os.Stdout)
	return true, t.execute(args)
}
