package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	clientassets "github.com/doc66666/Rhyaxon"

	emb "github.com/doc66666/Rhyaxon/internal/embedding"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "--rhyaxon-lab07-simulator" && (os.Args[2] == "S3" || os.Args[2] == "S5") {
		serveProbe(os.Stdin, os.Stdout, os.Args[2])
		return
	}
	if err := runClient(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

// Platform launchers are optional. Preserve the command line of standalone
// hosts, the Windows shell and builds without the desktop assets.
var platformCommand func([]string) (bool, error)

func runClient(args []string) error {
	if platformCommand != nil {
		if handled, err := platformCommand(args); handled {
			return err
		}
	}
	if len(args) > 0 && (args[0] == "status" || args[0] == "tasks" || args[0] == "logs") {
		return readConsole(args, os.Stdout)
	}
	return run(args)
}

func run(args []string) error {
	return runServer(args, nil)
}

func runServer(args []string, serve func(context.Context, net.Listener, *http.Server) error) error {
	embedding := flag.String("embedding", "", "local NVIDIA encoder: devices, setup or check (no chat or network service)")
	port := flag.Int("port", 47831, "loopback port")
	mobile := mobileFlags()
	defaultState, defaultWorkspace, defaultNode := ".local/state.json", ".", ""
	if clientassets.Bundled {
		defaultState, defaultWorkspace, defaultNode = "", "", "auto"
	}
	db := flag.String("state", defaultState, "state file (packaged default: user config directory)")
	dir := flag.String("workspace", defaultWorkspace, "tool root (packaged default: ~/Rhyaxon/Workspace)")
	llama := flag.String("llama", "", "llama-server executable")
	gguf := flag.String("gguf", "", "local GGUF file")
	setup := flag.Bool("setup-network", false, "require desktop lighthouse, model and subnet setup")
	node := flag.String("node", defaultNode, "auto for subnet setup, or an existing alias such as lab/pc")
	guides := flag.String("guides", "", "optional local guide manifest (JSON, owner read only)")
	extensions := flag.String("extensions", "", "trusted Skill, MCP server and hardware probe manifest (may start approved programs)")
	listen := flag.String("mesh-listen", "127.0.0.1:0", "paired mesh TCP endpoint (loopback by default, lan selects a private IPv4 interface)")
	udp := flag.String("mesh-udp", "", "optional UDP4 bind address for QUIC, e.g. 0.0.0.0:0")
	publicUDP := flag.String("mesh-udp-advertise", "", "reachable UDP IPv4:port (binds the same UDP port unless -mesh-udp is set)")
	var lighthouseFiles []string
	flag.Func("mesh-lighthouse", "private lighthouse access file (repeat in preference order for failover)", func(path string) error {
		if path == "" {
			return errors.New("empty lighthouse access file")
		}
		lighthouseFiles = append(lighthouseFiles, path)
		return nil
	})
	udp6 := flag.String("mesh-udp6", "", "optional paired-device IPv6 QUIC listener, e.g. [::]:0")
	stunServer := flag.String("mesh-stun", "", "optional STUN host:port to discover the public candidate on the same UDP socket")
	advertise := flag.String("mesh-advertise", "", "reachable TCP host:port for signed invitations (e.g. a public IP with a forwarded port)")
	discovery := flag.String("mesh-discovery", "", "optional IPv4 multicast group:port for paired address changes")
	resumeCommitted := flag.Bool("resume-committed", true, "continue interrupted work after restart when all outstanding receipts are confirmed (may call the model)")
	discoveryInterface := flag.String("mesh-interface", "", "multicast interface name or local IPv4 address")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "潮生  rhyaxon [启动选项]\n本机查询  rhyaxon status | tasks | logs  [-port 47831] [-json]")
		flag.PrintDefaults()
	}
	if err := flag.CommandLine.Parse(args); err != nil {
		return err
	}
	if flag.NArg() != 0 {
		return errors.New("未知命令，请使用 -help 查看启动选项与本机查询命令")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if *embedding != "" {
		switch *embedding {
		case "devices":
			devices, err := emb.Devices(ctx)
			if err != nil {
				return err
			}
			return json.NewEncoder(os.Stdout).Encode(devices)
		case "setup":
			if err := emb.Setup(ctx, func(s string) { fmt.Fprintln(os.Stderr, s) }); err != nil {
				return err
			}
			fmt.Println("编码环境已准备，可用 -embedding check 验证本机 GPU。")
			return nil
		case "check":
			g, err := emb.OpenCUDA(ctx, emb.DefaultGPU())
			if err != nil {
				return err
			}
			defer g.Close()
			return json.NewEncoder(os.Stdout).Encode(g.Info())
		default:
			return errors.New("-embedding 仅支持 devices、setup 或 check")
		}
	}
	addr := "127.0.0.1:" + strconv.Itoa(*port)
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer l.Close()
	addr = l.Addr().String()
	if clientassets.Bundled {
		if err = clientPaths(flag.CommandLine, db, dir); err != nil {
			return err
		}
	}
	base, name, key := os.Getenv("RHYAX_BASE_URL"), os.Getenv("RHYAX_MODEL"), os.Getenv("RHYAX_API_KEY")
	if ds := strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY")); base == "" && ds != "" {
		base = "https://api.deepseek.com"
		key = ds
		if name == "" {
			name = "deepseek-flash"
		}
	}
	if *setup {
		base, name, key = "", "", ""
	}
	os.Unsetenv("DEEPSEEK_API_KEY")
	os.Unsetenv("RHYAX_API_KEY")
	var model rhyax.Model = gatewayModel{}
	provider := &localProvider{path: *db + ".provider", source: "未配置"}
	if _, statErr := os.Stat(provider.path); statErr == nil {
		provider.saved = true
	}
	if !mobile.gateway && base == "" && *llama == "" && *gguf == "" && (clientassets.Bundled || provider.saved) {
		if provider.saved {
			if m, loadErr := provider.restore(); loadErr == nil {
				m.DiscoverContext(ctx)
				model = m
			} else {
				provider.source = "本机加密配置无法读取，请重新设置"
			}
		}
		name = model.Name()
	} else if mobile.gateway {
		name = model.Name()
		if *node == "" {
			*node = "auto"
		}
	} else {
		bundled := base == ""
		if base == "" {
			if *llama == "" || *gguf == "" {
				return errors.New("请通过 dev.ps1 启动本地模型，或配置 RHYAX_BASE_URL 和 RHYAX_MODEL，详见 docs/development.md")
			}
			var stop func()
			base, key, stop, err = startModel(ctx, *llama, *gguf)
			if err != nil {
				return err
			}
			defer stop()
			name = "Qwen2.5-0.5B"
		}
		m, err := rhyax.NewChatModel(base, name, key)
		if err != nil {
			return err
		}
		if err = m.Configure(os.Getenv("RHYAX_WORKER_MODEL"), os.Getenv("RHYAX_EFFORT"), bundled); err != nil {
			return err
		}
		if !bundled && strings.EqualFold(os.Getenv("RHYAX_API"), "responses") {
			m.UseResponses(true)
		}
		m.DiscoverContext(ctx)
		model = m
		provider.source = "启动配置"
		if !bundled {
			protocol := "chat"
			if strings.EqualFold(os.Getenv("RHYAX_API"), "responses") {
				protocol = "responses"
			}
			provider.active = providerConfig{Base: base, Name: name, Protocol: protocol, Worker: os.Getenv("RHYAX_WORKER_MODEL"), Effort: os.Getenv("RHYAX_EFFORT")}
		}
	}
	w, err := workspace.Open(*dir)
	if err != nil {
		return err
	}
	defer w.Close()
	explicit := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "workspace" {
			explicit = true
		}
	})
	e, err := rhyax.NewLocalAt(*db, model, w, explicit)
	if err != nil {
		return err
	}
	defer e.Close()
	stopNotices, err := configureNotices(e)
	if err != nil {
		return err
	}
	defer stopNotices()
	boot := &stationBoot{dir: *db + ".network"}
	if *setup {
		lighthouseFiles = []string{filepath.Join(boot.dir, "desktop-network")}
	}
	boot.open = func(id string, invitation json.RawMessage) (http.Handler, any, func(), error) {
		station := localStation(e, id)
		station.networkSetup = *setup
		station.resumeCommitted = *resumeCommitted
		if err := station.lesson.open(*db + ".lab07.json"); err != nil {
			return nil, nil, nil, err
		}
		station.publicUDP = *publicUDP
		if len(lighthouseFiles) > 0 {
			station.lighthouseFile, station.lighthouseBackups = lighthouseFiles[0], lighthouseFiles[1:]
		}
		station.udp6Addr = *udp6
		station.advertise, station.udpAddr, station.stunServer = *advertise, *udp, *stunServer
		station.discoveryAddr, station.discoveryInterface = *discovery, *discoveryInterface
		unmount := func() {}
		if *guides != "" {
			stop, err := station.mountGuides(ctx, *guides)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("load approved guides: %w", err)
			}
			unmount = stop
		}
		if *extensions != "" {
			stop, err := station.mountExtensions(ctx, *extensions)
			if err != nil {
				unmount()
				return nil, nil, nil, fmt.Errorf("load approved extensions: %w", err)
			}
			previous := unmount
			unmount = func() { stop(); previous() }
		}
		if err := station.openExtensions(ctx, *db+".extensions"); err != nil {
			unmount()
			return nil, nil, nil, fmt.Errorf("加载本机扩展失败: %w", err)
		}
		previous := unmount
		unmount = func() { station.closeExtensions(); previous() }
		var reply any
		if id != "" {
			if err := station.connect(boot.dir, *listen); err != nil {
				unmount()
				return nil, nil, nil, err
			}
			if clientassets.Bundled && !*setup {
				if err := station.defaultCard(); err != nil {
					station.link.Close()
					unmount()
					return nil, nil, nil, err
				}
			}
			if len(invitation) > 0 {
				acc, err := station.action(ctx, request{Op: "accept", Payload: invitation})
				if err != nil {
					station.link.Close()
					unmount()
					return nil, nil, nil, err
				}
				reply = acc
				if back, ok := station.link.(interface {
					returnEnrollment(context.Context, json.RawMessage, any) bool
				}); ok {
					if back.returnEnrollment(ctx, invitation, acc) {
						reply = nil
					} else {
						station.keepReceipt(invitation, acc, back.returnEnrollment)
					}
				}
			}
		}
		watchCtx, done := context.WithCancel(ctx)
		go station.peripherals.watch(watchCtx)
		watchDone := make(chan struct{})
		if id != "" {
			go func() { defer close(watchDone); station.watch(watchCtx) }()
		} else {
			close(watchDone)
		}
		mobile.station.Store(station)
		return station.handler(e, addr), reply, func() {
			done()
			<-watchDone
			if station.link != nil {
				station.link.Close()
			}
			unmount()
		}, nil
	}
	var setupHandler func(http.Handler) http.Handler
	if *setup {
		if mobile.gateway || *node != "auto" {
			return errors.New("网络初始化需要桌面客户端")
		}
		setupHandler, err = setupNetwork(boot, e, provider, mobile, addr, lighthouseFiles[0])
		if err != nil {
			return err
		}
	} else if err := boot.start(*node); err != nil {
		return err
	}
	defer boot.close()
	mobile.phoneFile = *db + ".phones"
	if err := mobile.start(); err != nil {
		return err
	}
	defer mobile.close()
	handler := mobile.local(boot, addr)
	if setupHandler != nil {
		handler = setupHandler(handler)
	}
	if !mobile.gateway {
		handler = provider.handler(e, addr, handler)
	}
	srv := http.Server{Handler: localOnly(addr, handler), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	if serve != nil {
		return serve(ctx, l, &srv)
	}
	go func() { <-ctx.Done(); _ = srv.Close() }()
	log.Printf("Rhyaxon · 潮生  http://%s  ·  %s", addr, name)
	if clientassets.Bundled && os.Getenv("RHYAXON_WINDOW") == "1" {
		fmt.Fprintln(os.Stdout, "READY http://"+addr+"/")
		go func() { _, _ = io.Copy(io.Discard, os.Stdin); cancel() }()
	}
	err = srv.Serve(l)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func startModel(ctx context.Context, path, file string) (string, string, func(), error) {
	// Use a fresh loopback port and credential for this child only.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", "", nil, err
	}
	addr := listener.Addr().String()
	_, port, _ := net.SplitHostPort(addr)
	listener.Close()
	token := make([]byte, 24)
	if _, err = rand.Read(token); err != nil {
		return "", "", nil, err
	}
	key := hex.EncodeToString(token)
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, path, "--host", "127.0.0.1", "--port", port, "-m", file, "--alias", "Qwen2.5-0.5B",
		"--parallel", "3", "-c", "24576", "--threads", "4", "--no-webui", "--no-slots", "--offline", "--log-disable")
	cmd.Env = append(os.Environ(), "LLAMA_API_KEY="+key)
	if err = cmd.Start(); err != nil {
		cancel()
		return "", "", nil, err
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	stop := func() { cancel(); <-done }
	client := http.Client{Timeout: time.Second}
	deadline := time.NewTimer(60 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case <-done:
			cancel()
			return "", "", nil, errors.New("llama-server 已退出，请检查 GGUF 和运行环境")
		case <-deadline.C:
			stop()
			return "", "", nil, errors.New("等待本地模型超时")
		case <-time.After(200 * time.Millisecond):
			req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+addr+"/v1/models", nil)
			req.Header.Set("Authorization", "Bearer "+key)
			res, err := client.Do(req)
			if err == nil {
				res.Body.Close()
				if res.StatusCode == 200 {
					return "http://" + addr + "/v1", key, stop, nil
				}
			}
		}
	}
}

func handler(e *rhyax.Engine, addr string) http.Handler {
	return localStation(e, "").handler(e, addr)
}
func (s *station) handler(e *rhyax.Engine, addr string) http.Handler {
	mux := http.NewServeMux()
	s.mount(mux)
	mux.HandleFunc("GET /api/console/{view}", s.consoleView)
	mountFiles(mux, e)
	for route, file := range map[string]string{
		"/noto-sans-sc.woff2": "assets/noto-sans-sc.woff2", "/noto-sans-sc-OFL.txt": "assets/noto-sans-sc-OFL.txt",
		"/jetbrains-mono.woff2": "assets/jetbrains-mono.woff2", "/jetbrains-mono-OFL.txt": "assets/jetbrains-mono-OFL.txt",
		"/{$}": "web/index.html", "/app.js": "web/dist/app.js", "/shell.css": "web/shell.css", "/station.css": "web/station.css", "/style.css": "web/style.css", "/beacons.svg": "assets/beacons.svg",
	} {
		mux.HandleFunc("GET "+route, func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, clientassets.Files, file) })
	}
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		b := e.Console()
		w.Header().Set("Content-Type", "application/json")
		w.Write(b)
	})
	mux.HandleFunc("GET /api/images/{id}", func(w http.ResponseWriter, r *http.Request) {
		b, mime, err := e.Image(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", mime)
		w.Write(b)
	})
	mux.HandleFunc("POST /api/command", func(w http.ResponseWriter, r *http.Request) {
		if strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" {
			http.Error(w, "请使用 JSON", 415)
			return
		}
		var c rhyax.Command
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, rhyax.MaxUpload))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&c); err != nil {
			http.Error(w, "请求格式无效", 400)
			return
		}
		request, err := e.SendTracked(c)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(struct {
			OK      bool   `json:"ok"`
			Request string `json:"request,omitempty"`
		}{true, request})
	})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		rc := http.NewResponseController(w)
		var last uint64
		invites := s.coop.invitationWatch()
		for {
			_, v, changed := e.Snapshot()
			p, stream := e.Streaming()
			_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if v != last {
				if _, err := fmt.Fprintf(w, "data: %d\n\n", v); err != nil {
					return
				}
				last = v
			}
			data, _ := json.Marshal(p)
			if _, err := fmt.Fprintf(w, "event: preview\ndata: %s\n\n", data); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
			select {
			case <-r.Context().Done():
				return
			case <-changed:
			case <-stream:
			case <-invites:
				invites = s.coop.invitationWatch()
				_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if _, err := fmt.Fprint(w, "event: invitation\ndata: changed\n\n"); err != nil {
					return
				}
			case <-time.After(20 * time.Second):
			}
		}
	})
	return localOnly(addr, mux)
}

func localOnly(addr string, mux http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		// Opening a shared workbench link is a navigation, not an API call.
		home := r.Method == http.MethodGet && r.URL.Path == "/" && r.URL.RawQuery == "" &&
			r.Header.Get("Sec-Fetch-Mode") == "navigate" && r.Header.Get("Sec-Fetch-Dest") == "document" &&
			r.Header.Get("Sec-Fetch-User") == "?1" && origin == ""
		if r.Host != addr || origin != "" && origin != "http://"+addr || r.Header.Get("Sec-Fetch-Site") == "cross-site" && !home {
			http.Error(w, "仅允许本机同源访问", 403)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; frame-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		mux.ServeHTTP(w, r)
	})
}
