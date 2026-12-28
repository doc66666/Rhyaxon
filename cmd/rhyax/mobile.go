package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	clientassets "github.com/doc66666/Rhyaxon"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// The phone service has no HTTP forwarding path to the desktop. Local-only
// paired owner phones follow the live subnet. Older limited links keep their original scope.
type mobileHub struct {
	phoneFile               string
	gateway                 bool
	listen, host, cert, key string
	url, fingerprint        string
	server                  *http.Server
	station                 atomic.Pointer[station]
	mu                      sync.Mutex
	pending                 *mobileTicket
	sessions                map[string]*mobileSession
}
type mobileGrant struct {
	Own     bool     `json:"own,omitempty"`
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Write   bool     `json:"write"`
	Studio  bool     `json:"studio,omitempty"`
	Devices []string `json:"devices"`
	Until   int64    `json:"until"`
}
type mobileTicket struct {
	mobileGrant
	code     string
	attempts int
}
type mobileSession struct {
	mobileGrant
	ctx    context.Context
	cancel context.CancelFunc
}
type gatewayModel struct{}

func (gatewayModel) NetworkOnly() bool { return true }
func (gatewayModel) Name() string      { return "网络接入 · 本机无模型" }
func (gatewayModel) Generate(context.Context, rhyax.Input) (string, error) {
	return "", errors.New("本机尚未配置模型，请打开本机设置中的「模型与 API」，或选择子网内可用的电脑执行")
}
func mobileFlags() *mobileHub {
	m := &mobileHub{}
	flag.BoolVar(&m.gateway, "gateway", false, "connect to authorized devices without loading a local chat model")
	flag.StringVar(&m.listen, "mobile-listen", "", "optional HTTPS phone endpoint, e.g. 192.168.1.50:47833")
	flag.StringVar(&m.host, "mobile-host", "", "DNS name or public IP used by phones (required for wildcard binds)")
	flag.StringVar(&m.cert, "mobile-cert", "", "trusted phone TLS certificate chain (PEM)")
	flag.StringVar(&m.key, "mobile-key", "", "matching private key (PEM)")
	return m
}
func (m *mobileHub) certificate(host string) (tls.Certificate, error) {
	if m.cert != "" || m.key != "" {
		pair, err := tls.LoadX509KeyPair(m.cert, m.key)
		if err != nil {
			return tls.Certificate{}, err
		}
		leaf, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil || leaf.VerifyHostname(host) != nil || time.Now().After(leaf.NotAfter) || time.Now().Before(leaf.NotBefore) {
			return tls.Certificate{}, errors.New("手机入口证书与访问地址不匹配或已过期")
		}
		return pair, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{NotBefore: now.Add(-time.Minute), NotAfter: now.Add(48 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	if ip := net.ParseIP(host); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else {
		tmpl.DNSNames = []string{host}
	}
	raw, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	return tls.Certificate{Certificate: [][]byte{raw}, PrivateKey: key}, err
}
func (m *mobileHub) start() error {
	if m.listen == "" {
		if m.host != "" || m.cert != "" || m.key != "" {
			return errors.New("请先指定 -mobile-listen")
		}
		return nil
	}
	l, err := net.Listen("tcp", m.listen)
	if err != nil {
		return err
	}
	host, port, _ := net.SplitHostPort(l.Addr().String())
	if m.host != "" {
		host = strings.ToLower(m.host)
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsUnspecified() || ip.IsMulticast() {
			l.Close()
			return errors.New("手机入口需指定真实设备地址 -mobile-host")
		}
		host = ip.String()
	} else if len(host) > 253 || !regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`).MatchString(host) {
		l.Close()
		return errors.New("无效的手机访问地址")
	}
	pair, err := m.certificate(host)
	if err != nil {
		l.Close()
		return err
	}
	m.url = "https://" + net.JoinHostPort(host, port)
	if port == "443" {
		m.url = "https://" + strings.TrimSuffix(net.JoinHostPort(host, port), ":443")
	}
	m.fingerprint = fmt.Sprintf("%X", sha256.Sum256(pair.Certificate[0]))
	m.sessions = make(map[string]*mobileSession)
	if err := m.restorePhones(); err != nil {
		l.Close()
		return err
	}
	m.server = &http.Server{Handler: m, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 12 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}}}
	go func() {
		if err := m.server.ServeTLS(l, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("手机入口已关闭 %v", err)
		}
	}()
	log.Printf("手机入口 %s  ·  请在本机工作台 /mobile 配对", m.url)
	return nil
}
func (m *mobileHub) close() {
	if m.server == nil {
		return
	}
	_ = m.server.Close()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		s.cancel()
	}
	clear(m.sessions)
	m.pending = nil
}

//go:embed mobile.html
var mobileHTML []byte

//go:embed mobile.css
var mobileCSS []byte

func mobilePage(w http.ResponseWriter, r *http.Request, base string) bool {
	if r.Method != "GET" {
		return false
	}
	switch r.URL.Path {
	case base:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(mobileHTML)
	case "/mobile.css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write(mobileCSS)
	case "/mobile.js", "/beacons.svg":
		f := "web/dist/mobile.js"
		if r.URL.Path == "/beacons.svg" {
			f = "assets/beacons.svg"
		}
		http.ServeFileFS(w, r, clientassets.Files, f)
	default:
		return false
	}
	return true
}
func mobileRead(w http.ResponseWriter, r *http.Request, origin string, out any) bool {
	if r.Method != "POST" || r.Header.Get("Origin") != origin || r.Header.Get("Content-Type") != "application/json" {
		http.Error(w, "仅接受同源请求", 403)
		return false
	}
	limit := int64(32 << 10)
	if _, phone := out.(*mobileRequest); phone && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		limit = 768 << 10
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil || decodeLocal(body, out) != nil {
		http.Error(w, "请求格式不正确", 400)
		return false
	}
	return true
}
func mobileReply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
func (m *mobileHub) expireLocked() {
	now := time.Now().Unix()
	if m.pending != nil && m.pending.Until <= now {
		m.pending = nil
	}
	for token, s := range m.sessions {
		if !s.Own && s.Until <= now {
			s.cancel()
			delete(m.sessions, token)
		}
	}
}
func (m *mobileHub) local(next http.Handler, addr string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mobilePage(w, r, "/mobile") {
			return
		}
		if r.URL.Path != "/api/mobile-admin" {
			next.ServeHTTP(w, r)
			return
		}
		var q struct {
			Action, Name, ID   string
			Write, Studio, Own bool
			Devices            []string
		}
		if !mobileRead(w, r, "http://"+addr, &q) {
			return
		}
		s := m.station.Load()
		m.mu.Lock()
		defer m.mu.Unlock()
		if q.Action == "start" && s != nil && !m.gateway && m.url == "" {
			addr := phoneLAN()
			if addr == "" {
				http.Error(w, "请先连接局域网", 409)
				return
			}
			m.listen = net.JoinHostPort(addr, "0")
			if err := m.start(); err != nil {
				m.url = ""
				m.listen = ""
				http.Error(w, "手机入口启动失败，请检查网络", 409)
				return
			}
			q.Action = "status"
		}
		if m.url == "" || s == nil {
			mobileReply(w, map[string]bool{"disabled": m.url == "", "setup": s == nil})
			return
		}
		devices := s.mobileTargets()
		if m.gateway {
			delete(devices, "local")
		}
		m.expireLocked()
		switch q.Action {
		case "status":
		case "cancel":
			m.pending = nil
		case "invite":
			name := strings.TrimSpace(q.Name)
			if q.Own {
				if !managedOwner(s.host.Owner) {
					http.Error(w, "请先加入我的子网", 409)
					return
				}
				q.Write, q.Studio = true, true
				q.Devices = nil
				for id := range devices {
					q.Devices = append(q.Devices, id)
				}
			}
			if name == "" || len([]rune(name)) > 32 || len(q.Devices) == 0 {
				http.Error(w, "请填写手机名称，并至少选择一台设备", 400)
				return
			}
			for _, id := range q.Devices {
				if devices[id].ID == "" {
					http.Error(w, "设备授权已变化，请刷新", 409)
					return
				}
			}
			code, err := rand.Int(rand.Reader, big.NewInt(1_000_000_000_000))
			if err != nil {
				http.Error(w, "无法生成配对码", 500)
				return
			}
			m.pending = &mobileTicket{mobileGrant: mobileGrant{Own: q.Own, ID: rand.Text(), Name: name, Devices: q.Devices, Write: q.Write, Studio: q.Studio, Until: time.Now().Add(24 * time.Hour).Unix()}, code: fmt.Sprintf("%012d", code), attempts: 6}
		case "revoke":
			for token, sess := range m.sessions {
				if sess.ID == q.ID {
					if sess.Own && m.savePhonesLocked(token) != nil {
						http.Error(w, "手机移除失败，请重试", 500)
						return
					}
					sess.cancel()
					delete(m.sessions, token)
				}
			}
		default:
			http.Error(w, "未知操作", 400)
			return
		}
		var phones []mobileGrant
		for _, sess := range m.sessions {
			phones = append(phones, sess.mobileGrant)
		}
		out := map[string]any{"url": m.url, "fingerprint": m.fingerprint, "temporary": m.cert == "", "phones": phones, "devices": devices, "gateway": m.gateway}
		if m.pending != nil {
			out["invite"] = m.pending.mobileGrant
			out["code"] = m.pending.code
		}
		mobileReply(w, out)
	})
}
func (m *mobileHub) pair(w http.ResponseWriter, code string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked()
	t := m.pending
	if t == nil || subtle.ConstantTimeCompare([]byte(code), []byte(t.code)) != 1 {
		if t != nil {
			t.attempts--
			if t.attempts <= 0 {
				m.pending = nil
			}
		}
		http.Error(w, "配对码无效或已过期", 401)
		return
	}
	token := rand.Text()
	g := t.mobileGrant
	// The pairing code is shared, but a phone's session and revocation ID are not.
	g.ID = rand.Text()
	names := make(map[string]bool, len(m.sessions))
	for _, session := range m.sessions {
		names[session.Name] = true
	}
	for i := 2; names[g.Name]; i++ {
		g.Name = fmt.Sprintf("%s %d", t.Name, i)
	}
	var ctx context.Context
	var cancel context.CancelFunc
	if g.Own {
		g.Until = 0
		ctx, cancel = context.WithCancel(context.Background())
	} else {
		g.Until = time.Now().Add(12 * time.Hour).Unix()
		ctx, cancel = context.WithDeadline(context.Background(), time.Unix(g.Until, 0))
	}
	digest := phoneDigest(token)
	m.sessions[digest] = &mobileSession{g, ctx, cancel}
	if g.Own && m.savePhonesLocked("") != nil {
		cancel()
		delete(m.sessions, digest)
		http.Error(w, "配对保存失败，请重试", 500)
		return
	}
	t.attempts = 6
	mobileReply(w, map[string]any{"token": token})
}

var mobileMessageKey = regexp.MustCompile(`^[0-9a-f]{32}$`)

// A restarted laptop may still have an apparently live connection. Allow
// one fresh read after the transport drains it. Never replay a send here.
func (s *station) readMobile(ctx context.Context, peer string, studio bool) (any, error) {
	req := deskRequest{Action: "mobile.view"}
	if studio {
		req.ID = "studio"
	}
	read, stop := context.WithTimeout(ctx, 1200*time.Millisecond)
	out, err := s.callDesk(read, peer, req)
	timeout := errors.Is(read.Err(), context.DeadlineExceeded)
	stop()
	if err == nil || ctx.Err() != nil || errors.Is(err, c.ErrDenied) || (!timeout && !errors.Is(err, c.ErrOffline) && !errors.Is(err, context.DeadlineExceeded)) {
		return out, err
	}
	retry, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return s.callDesk(retry, peer, req)
}

func (m *mobileHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; object-src 'none'")
	if r.TLS == nil || "https://"+r.Host != m.url || r.Header.Get("Sec-Fetch-Site") == "cross-site" && r.Method != "GET" {
		http.Error(w, "手机入口地址不匹配", 403)
		return
	}
	if mobilePage(w, r, "/") {
		return
	}
	if r.URL.Path != "/api/mobile" {
		http.NotFound(w, r)
		return
	}
	var q mobileRequest
	if !mobileRead(w, r, m.url, &q) {
		return
	}
	if q.Action == "pair" {
		m.pair(w, q.Code)
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	m.mu.Lock()
	m.expireLocked()
	token = phoneDigest(token)
	session := m.sessions[token]
	if !ok || session == nil {
		m.mu.Unlock()
		http.Error(w, "请重新配对", 401)
		return
	}
	if q.Action == "logout" {
		if session.Own && m.savePhonesLocked(token) != nil {
			m.mu.Unlock()
			http.Error(w, "移除失败，请重试", 500)
			return
		}
		delete(m.sessions, token)
		session.cancel()
		m.mu.Unlock()
		mobileReply(w, true)
		return
	}
	m.mu.Unlock()
	s := m.station.Load()
	if s == nil {
		http.Error(w, "请先在电脑完成设备登记", 503)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 9*time.Second)
	defer cancel()
	stop := context.AfterFunc(session.ctx, cancel)
	defer stop()
	allowed := s.mobileTargets()
	if m.gateway {
		delete(allowed, "local")
	}
	targets := map[string]mobileTarget{}
	for _, id := range session.Devices {
		if d, ok := allowed[id]; ok {
			targets[id] = d
		}
	}
	if session.Own {
		targets = allowed
	}
	target, ok := targets[q.Device]
	if session.ctx.Err() != nil {
		http.Error(w, "请重新配对", 401)
		return
	}
	reply := map[string]any{"name": session.Name, "write": session.Write, "devices": targets, "until": session.Until, "gateway": m.gateway}
	if session.Studio {
		reply["studio"] = true
		if q.Action == "status" {
			s.mobileIndex(targets, reply)
			ids := map[string]string{}
			for id, t := range targets {
				ids[mobileRef(t.peer)] = id
			}
			reply["identities"] = ids
		}
	}
	switch q.Action {
	case "status":
		if ok {
			raw, err := s.readMobile(ctx, target.peer, session.Studio)
			if err == nil {
				var view mobileView
				switch v := raw.(type) {
				case mobileView:
					view = v
				case json.RawMessage:
					err = json.Unmarshal(v, &view)
				default:
					err = errors.New("invalid view")
				}
				if err == nil {
					reply["view"] = view
				}
			}
			if reply["view"] == nil {
				reply["unavailable"] = true
			}
		}
	case "send":
		if !ok || !session.Write {
			http.Error(w, "当前没有发送权限", 403)
			return
		}
		text := strings.TrimSpace(q.Text)
		if !mobileMessageKey.MatchString(q.Key) || text == "" || len([]rune(text)) > 6000 {
			http.Error(w, "请填写 1 至 6000 字的内容", 400)
			return
		}
		if !session.Studio && (q.Run != "" || q.Card != "" || q.Steer != "") {
			http.Error(w, "请更新接入站并重新配对", 403)
			return
		}
		payload, _ := json.Marshal(rhyax.DeviceInput{Key: session.ID + "." + q.Key, Text: text, Run: q.Run, TimerCard: q.Card, Steer: q.Steer})
		if _, err := s.callDesk(ctx, target.peer, deskRequest{Action: "send", Data: payload}); err != nil {
			http.Error(w, "尚未取得回执，请检查设备连接后原文重试", 503)
			return
		}
	default:
		if !ok || !session.Studio || (!session.Write && !q.readOnly()) {
			http.Error(w, "没有工作台权限", 403)
			return
		}
		if !q.readOnly() {
			if !mobileMessageKey.MatchString(q.Key) {
				http.Error(w, "请求编号无效", 400)
				return
			}
			q.Key = session.ID + "." + q.Key
		}
		out, err := s.mobileAction(ctx, target, q)
		if err != nil {
			code := 409
			if errors.Is(err, c.ErrDenied) {
				code = 403
			}
			if errors.Is(err, c.ErrOffline) || ctx.Err() != nil {
				code = 503
			}
			http.Error(w, "设备状态已变化，请刷新", code)
			return
		}
		reply["result"] = out
	}
	if session.ctx.Err() != nil {
		http.Error(w, "请重新配对", 401)
		return
	}
	mobileReply(w, reply)
}

func phoneLAN() string {
	interfaces, _ := net.Interfaces()
	for _, n := range interfaces {
		if n.Flags&net.FlagUp == 0 || n.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := n.Addrs()
		for _, a := range addrs {
			ip, _, _ := net.ParseCIDR(a.String())
			if ip.To4() != nil && ip.IsPrivate() {
				return ip.String()
			}
		}
	}
	return ""
}
