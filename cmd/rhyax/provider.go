package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

type providerConfig struct {
	Base     string `json:"base"`
	Name     string `json:"name"`
	Worker   string `json:"worker"`
	Protocol string `json:"protocol"`
	Effort   string `json:"effort"`
	Key      string `json:"key,omitempty"`
}
type localProvider struct {
	mu     sync.Mutex
	path   string
	active providerConfig // display fields only
	key    string         // local settings only, never import credentials from the environment
	keyRef string         // random per selection, independent of the key
	source string
	saved  bool
}

func (q providerConfig) display() providerConfig { q.Key = ""; return q }

func (p *localProvider) setActive(q providerConfig) {
	p.active = q.display()
	p.key = q.Key
	p.keyRef = ""
	if q.Key != "" {
		p.keyRef = rand.Text()
	}
}

func (q providerConfig) model() (*rhyax.ChatModel, error) {
	if q.Protocol != "chat" && q.Protocol != "responses" || len(q.Name) > 180 || len(q.Worker) > 180 || len(q.Base) > 1500 || strings.ContainsAny(q.Key+q.Name+q.Worker, "\r\n") {
		return nil, errors.New("请检查模型名称与接口类型")
	}
	u, err := url.Parse(q.Base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || strings.HasSuffix(q.Base, "/chat/completions") || strings.HasSuffix(q.Base, "/responses") {
		return nil, errors.New("请填写 API 根地址，去掉调用路径、参数和密钥")
	}
	if q.Key == "" && u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" && u.Hostname() != "::1" {
		return nil, errors.New("请填写 API 密钥")
	}
	m, err := rhyax.NewChatModel(q.Base, q.Name, q.Key)
	if err != nil {
		return nil, errors.New("请填写模型名并使用 HTTPS 服务地址，本机可使用 HTTP")
	}
	if err = m.Configure(q.Worker, q.Effort, false); err != nil {
		return nil, errors.New("请选择有效的思考强度")
	}
	m.UseResponses(q.Protocol == "responses")
	return m, nil
}
func (p *localProvider) restore() (*rhyax.ChatModel, error) {
	b, err := os.ReadFile(p.path)
	if err != nil {
		return nil, err
	}
	p.saved = true
	raw, err := sealProvider(b, true)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	var q providerConfig
	if err = json.Unmarshal(raw, &q); err != nil {
		return nil, err
	}
	m, err := q.model()
	if err == nil {
		p.setActive(q)
		p.source = "Windows 加密配置"
	}
	return m, err
}
func (p *localProvider) store(q providerConfig, save bool) error {
	if !save {
		if p.saved {
			if err := os.Remove(p.path); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		p.saved = false
		return nil
	}
	raw, err := json.Marshal(q)
	if err != nil {
		return err
	}
	defer clear(raw)
	b, err := sealProvider(raw, false)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(p.path), ".model-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), p.path)
	}
	if err == nil {
		p.saved = true
	}
	return err
}

// Only a catalog read. Some compatible services implement inference without
// /models, so an unavailable catalog must never prevent manual configuration.
func (q providerConfig) check(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", q.Base+"/models", nil)
	if err != nil {
		return "", errors.New("服务地址格式不正确")
	}
	if q.Key != "" {
		req.Header.Set("Authorization", "Bearer "+q.Key)
	}
	cl := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := cl.Do(req)
	if err != nil {
		return "", errors.New("无法连接模型服务，请检查本机网络、代理和地址")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 401, 403:
		return "", errors.New("服务拒绝访问，请核对密钥和模型权限")
	case 429:
		return "", errors.New("服务请求受限，请稍后再试")
	case 200:
	default:
		return "", errors.New("无法读取模型目录，可核对地址或直接应用配置")
	}
	var list struct{ Data []struct{ ID string } }
	if json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&list) != nil || list.Data == nil {
		return "", errors.New("未返回有效模型目录，请核对服务地址")
	}
	found, worker := false, q.Worker == ""
	for _, m := range list.Data {
		found = found || m.ID == q.Name
		worker = worker || m.ID == q.Worker
	}
	if !found || !worker {
		return "目录可访问，但未列出所填的全部模型，请核对名称。未进行推理。", nil
	}
	return "服务可达，目录中有指定模型。未进行推理。", nil
}

// Registered outside the station and mobile handlers. Never reachable from
// a remote desk, a paired phone, or a forwarded station operation.
func (p *localProvider) handler(e *rhyax.Engine, addr string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/local-model" {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != "POST" || r.Header.Get("Origin") != "http://"+addr || r.Header.Get("X-Rhyaxon-Local") != "settings" || strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]) != "application/json" {
			http.Error(w, "请从本机设置操作", 403)
			return
		}
		var q struct {
			providerConfig
			KeyRef string `json:"keyRef"`
			Action string
			Save   bool
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
		d.DisallowUnknownFields()
		if d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF {
			http.Error(w, "无效的配置请求", 400)
			return
		}
		q.Base = strings.TrimRight(strings.TrimSpace(q.Base), "/")
		q.Name = strings.TrimSpace(q.Name)
		q.Key = strings.TrimSpace(q.Key)
		q.Worker = strings.TrimSpace(q.Worker)
		p.mu.Lock()
		defer p.mu.Unlock()
		var msg string
		var err error
		switch q.Action {
		case "status":
		case "check", "apply", "clear":
			var selected rhyax.Model = gatewayModel{}
			if q.Action != "clear" {
				// Require an explicit selection and the exact same API root. A
				// stale settings tab cannot silently pick up a replacement key.
				if q.KeyRef != "" {
					if q.Key != "" || q.KeyRef != p.keyRef || q.Base != p.active.Base {
						err = errors.New("密钥或服务地址已变更，请重新打开设置或输入新密钥")
						break
					}
					q.Key = p.key
				}
				m, problem := q.model()
				if problem != nil {
					err = problem
					break
				}
				if q.Action == "check" {
					msg, err = q.check(r.Context())
					break
				}
				if q.Save && !canSaveProvider {
					err = errors.New("此设备暂时仅支持本次使用")
					break
				}
				m.DiscoverContext(r.Context())
				if r.Context().Err() != nil {
					return
				}
				selected = m
			} else {
				q.providerConfig = providerConfig{}
				q.Save = false
			}
			err = e.SwitchModel(selected, func() error { return p.store(q.providerConfig, q.Save) })
			if err == nil {
				p.setActive(q.providerConfig)
				p.source = "仅本次运行"
				msg = "配置已应用，后续对话和任务将使用新模型。"
				if p.saved {
					p.source = "Windows 加密配置"
				}
				if q.Action == "clear" {
					p.source = "未配置"
					msg = "已清除本机设置中的密钥，保留网络连接。"
				}
			}
		default:
			err = errors.New("无法识别的操作")
		}
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		var webStatus string
		if e != nil {
			webStatus = e.WebStatus()
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"config": p.active.display(), "webStatus": webStatus, "keyRef": p.keyRef, "source": p.source, "saved": p.saved, "canSave": canSaveProvider, "message": msg})
	})
}
