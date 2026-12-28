package mesh

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const entryProtocol = "rhyaxon-entry/v1"
const entryTTL = 24 * time.Hour

type entryPass struct {
	Until  time.Time
	Digest []byte // First registration from older, single-device servers.
}
type entryRequest struct {
	Op              string
	Key, Slot, Body []byte
	Until           time.Time
}
type entryReply struct {
	Error string
	Body  []byte
	Until time.Time
}
type entrySlot struct {
	Body, Publisher []byte
	Claim           []byte `json:",omitempty"` // Read legacy records without reserving the invitation.
	Until           time.Time
}

func sumEntry(b []byte) []byte { s := sha256.Sum256(b); return s[:] }
func passPath(dir string, ticket []byte) string {
	return filepath.Join(dir, "passes", hex.EncodeToString(sumEntry(ticket))+".json")
}

// Keep a separate grant per credential. The pass is the revocation root:
// registration never rewrites it, even if an admin revokes it concurrently.
func grantPath(file string, digest []byte) string {
	return filepath.Join(file+".devices", hex.EncodeToString(digest))
}

func (p entryPass) registered(file string, digest []byte) bool {
	if subtle.ConstantTimeCompare(p.Digest, digest) == 1 {
		return true
	}
	info, err := os.Stat(grantPath(file, digest))
	return err == nil && info.Mode().IsRegular()
}
func entryCode(prefix string, b []byte) string {
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}
func decodeCode(text, prefix string, n int) ([]byte, error) {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, prefix) {
		raw, err := base64.RawURLEncoding.Strict().DecodeString(text[len(prefix):])
		if err == nil && len(raw) == n {
			return raw, nil
		}
	}
	return nil, errors.New("请检查邀请码的类型和完整性")
}

// The bootstrap ticket pins the server before any credentials are sent.
// The client's independent random suffix is required after redemption.
func IssueLighthouseEntry(dir string) (string, time.Time, error) {
	a, err := readLight(filepath.Join(dir, "lighthouse.json"))
	if err != nil {
		return "", time.Time{}, err
	}
	id := make([]byte, 16)
	if _, err = rand.Read(id); err != nil {
		return "", time.Time{}, err
	}
	until := time.Now().UTC().Add(entryTTL)
	if err = writeJSONAtomic(passPath(dir, id), entryPass{Until: until}, 0600); err != nil {
		return "", time.Time{}, err
	}
	b := append(bytes.Clone(sumEntry(a.PublicKey)[:16]), id...)
	return entryCode("LH1-", b), until, nil
}

func (h *lighthouse) validAccess(key []byte) bool {
	if len(key) != 32 {
		return false
	}
	if subtle.ConstantTimeCompare(key, h.access.Access) == 1 {
		return true
	}
	if h.entryDir == "" {
		return false
	}
	var pass entryPass
	file := passPath(h.entryDir, key[:16])
	b, err := os.ReadFile(file)
	return err == nil && decodeStrict(b, &pass) == nil && pass.registered(file, sumEntry(key))
}

func (h *lighthouse) handleEntry(conn net.Conn) {
	var q entryRequest
	if err := json.NewDecoder(io.LimitReader(conn, 32768)).Decode(&q); err != nil {
		return
	}
	result := h.entry(q, time.Now())
	_ = json.NewEncoder(conn).Encode(result)
}

func (h *lighthouse) entry(q entryRequest, now time.Time) entryReply {
	denied := entryReply{Error: "灯塔邀请码无效、已撤销或已过期"}
	invalid := entryReply{Error: "子网邀请码无效、已撤销或已过期，请确认接入了同一灯塔"}
	storage := entryReply{Error: "灯塔暂时无法保存，请稍后重试"}
	if len(q.Key) != 32 {
		return denied
	}
	h.entryMu.Lock()
	defer h.entryMu.Unlock()
	digest := sumEntry(q.Key)
	if q.Op == "register" {
		file := passPath(h.entryDir, q.Key[:16])
		var p entryPass
		data, err := os.ReadFile(file)
		if err != nil || decodeStrict(data, &p) != nil {
			return denied
		}
		if p.registered(file, digest) {
			return entryReply{}
		}
		if !now.Before(p.Until) {
			return denied
		}
		if err := writeJSONAtomic(grantPath(file, digest), now.UTC(), 0600); err != nil {
			return storage
		}
		if !h.validAccess(q.Key) {
			return denied
		}
		return entryReply{}
	}
	if !h.validAccess(q.Key) {
		return entryReply{Error: "灯塔凭证已失效，请重新接入"}
	}
	if q.Op == "check" {
		return entryReply{}
	}
	if len(q.Slot) != 32 {
		return invalid
	}
	file := filepath.Join(h.entryDir, "invitations", hex.EncodeToString(q.Slot)+".json")
	var slot entrySlot
	data, err := os.ReadFile(file)
	if q.Op == "publish" && errors.Is(err, os.ErrNotExist) {
		if len(q.Body) < 32 || len(q.Body) > 16384 || !q.Until.After(now) || q.Until.After(now.Add(entryTTL+5*time.Minute)) {
			return invalid
		}
		slot = entrySlot{Body: q.Body, Publisher: digest, Until: q.Until}
		if slot.Until.After(now.Add(entryTTL)) {
			slot.Until = now.Add(entryTTL)
		}
		if writeJSONAtomic(file, slot, 0600) != nil {
			return storage
		}
		return entryReply{Until: slot.Until}
	}
	if err != nil || decodeStrict(data, &slot) != nil || !now.Before(slot.Until) {
		return invalid
	}
	switch q.Op {
	case "publish":
		if !bytes.Equal(slot.Publisher, digest) || !bytes.Equal(slot.Body, q.Body) {
			return invalid
		}
	case "cancel":
		if !bytes.Equal(slot.Publisher, digest) {
			return invalid
		}
		if os.Remove(file) != nil {
			return storage
		}
	case "view", "claim":
		return entryReply{Body: slot.Body, Until: slot.Until}
	default:
		return invalid
	}
	return entryReply{Until: slot.Until}
}

func entryRPC(ctx context.Context, a lightAccess, pin []byte, q entryRequest) (entryReply, []byte, error) {
	var result entryReply
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return result, nil, err
	}
	cert, err := makeTLSCertificate(&Identity{Node: "entry", PublicKey: pub, PrivateKey: priv}, time.Now())
	if err != nil {
		return result, nil, err
	}
	conf := clientTLSConfig(cert)
	conf.NextProtos = []string{entryProtocol}
	var key []byte
	conf.VerifyConnection = func(s tls.ConnectionState) error {
		k, e := peerPublicKey(s, time.Now())
		if e != nil || s.NegotiatedProtocol != entryProtocol || !bytes.Equal(sumEntry(k)[:16], pin) || (len(a.PublicKey) != 0 && !bytes.Equal(k, a.PublicKey)) {
			return errors.New("灯塔身份不匹配")
		}
		key = k
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	dial := tls.Dialer{Config: conf}
	conn, err := dial.DialContext(ctx, "tcp4", a.Address)
	if err != nil {
		return result, nil, errors.New("未能验证灯塔，请检查地址、邀请码和灯塔版本")
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	q.Key = a.Access
	if json.NewEncoder(conn).Encode(q) != nil || json.NewDecoder(io.LimitReader(conn, 32768)).Decode(&result) != nil {
		return result, nil, errors.New("灯塔连接中断，请重试")
	}
	if result.Error != "" {
		return result, nil, errors.New(result.Error)
	}
	return result, key, nil
}

func RegisterLighthouse(ctx context.Context, file, address, code string) error {
	raw, err := decodeCode(code, "LH1-", 32)
	if err != nil {
		return err
	}
	address = strings.TrimSpace(address)
	if !strings.Contains(address, ":") {
		address += ":49285"
	}
	ap, err := netip.ParseAddrPort(address)
	if err != nil || !ap.Addr().Is4() || ap.Addr().IsUnspecified() || ap.Addr().IsMulticast() || ap.Port() == 0 {
		return errors.New("请输入正确的灯塔 IPv4 地址")
	}
	a := lightAccess{Address: ap.String(), Access: make([]byte, 32)}
	copy(a.Access, raw[16:])
	// Retain a retryable credential when the last acknowledgement is lost.
	pending := file + ".pending"
	if old, e := readLight(pending); e == nil && bytes.Equal(old.Access[:16], raw[16:]) && old.Address == a.Address && bytes.Equal(old.PublicKey[:16], raw[:16]) {
		a.Access = old.Access
	} else {
		if _, e := rand.Read(a.Access[16:]); e != nil {
			return e
		}
		tmp := a
		tmp.PublicKey = raw
		if e := writeJSONAtomic(pending, tmp, 0600); e != nil {
			return e
		}
	}
	_, key, err := entryRPC(ctx, a, raw[:16], entryRequest{Op: "register"})
	if err != nil {
		return err
	}
	a.PublicKey = key
	if err = writeJSONAtomic(file, a, 0600); err == nil {
		_ = os.Remove(pending)
	}
	return err
}
func LighthouseAddress(file string) string { a, _ := readLight(file); return a.Address }
func callEntry(ctx context.Context, file string, q entryRequest) (entryReply, error) {
	a, err := readLight(file)
	if err != nil {
		return entryReply{}, err
	}
	res, _, err := entryRPC(ctx, a, sumEntry(a.PublicKey)[:16], q)
	return res, err
}
func CheckLighthouse(ctx context.Context, file string) error {
	_, err := callEntry(ctx, file, entryRequest{Op: "check"})
	return err
}

// The lighthouse only stores a random locator and an encrypted, signed
// invitation. It does not have a searchable directory of network names.
type NetworkInvitation struct {
	Network string
	Invite  Invitation
}

func boxFor(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}
func PublishNetwork(ctx context.Context, file, name string, inv Invitation) (string, error) {
	if err := CheckInvitation(inv, time.Now()); err != nil {
		return "", err
	}
	key := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		return "", err
	}
	box, err := boxFor(key)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(NetworkInvitation{name, inv})
	if err != nil {
		return "", err
	}
	slot := sumEntry(key)
	_, err = callEntry(ctx, file, entryRequest{Op: "publish", Slot: slot, Until: inv.ExpiresAt, Body: box.Seal(nil, nil, raw, slot)})
	if err != nil {
		return "", err
	}
	return entryCode("NET1-", key), nil
}
func ReadNetwork(ctx context.Context, file, code string, claim bool) (NetworkInvitation, error) {
	var inv NetworkInvitation
	key, err := decodeCode(code, "NET1-", 16)
	if err != nil {
		return inv, err
	}
	slot := sumEntry(key)
	op := "view"
	if claim {
		op = "claim"
	}
	reply, err := callEntry(ctx, file, entryRequest{Op: op, Slot: slot})
	if err != nil {
		return inv, err
	}
	box, err := boxFor(key)
	if err != nil {
		return inv, err
	}
	raw, err := box.Open(nil, nil, reply.Body, slot)
	if err != nil || decodeStrict(raw, &inv) != nil || CheckInvitation(inv.Invite, time.Now()) != nil || inv.Invite.JoinerAudience != "own-device" || !time.Now().Before(inv.Invite.ExpiresAt) {
		return inv, errors.New("子网邀请码无效或已过期")
	}
	return inv, nil
}
func CancelNetwork(ctx context.Context, file, code string) error {
	key, err := decodeCode(code, "NET1-", 16)
	if err != nil {
		return err
	}
	_, err = callEntry(ctx, file, entryRequest{Op: "cancel", Slot: sumEntry(key)})
	return err
}

// RevokeLighthouseEntry revokes this code and all registrations under it.
func RevokeLighthouseEntry(dir, code string) error {
	raw, err := decodeCode(code, "LH1-", 32)
	if err != nil {
		return err
	}
	a, err := readLight(filepath.Join(dir, "lighthouse.json"))
	if err != nil {
		return err
	}
	if !bytes.Equal(raw[:16], sumEntry(a.PublicKey)[:16]) {
		return errors.New("邀请码属于其他灯塔")
	}
	file := passPath(dir, raw[16:])
	if err := os.Remove(file); err != nil {
		return err
	}
	return os.RemoveAll(file + ".devices")
}

func (h *lighthouse) expireEntries(ctx context.Context) {
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for {
		for _, sub := range []string{"passes", "invitations"} {
			dir := filepath.Join(h.entryDir, sub)
			files, _ := os.ReadDir(dir)
			for _, f := range files {
				if ctx.Err() != nil {
					return
				}
				if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
					continue
				}
				path := filepath.Join(dir, f.Name())
				h.entryMu.Lock()
				var entry entryPass
				if raw, err := os.ReadFile(path); err == nil && json.Unmarshal(raw, &entry) == nil && !entry.Until.IsZero() && !time.Now().Before(entry.Until) && len(entry.Digest) == 0 {
					// Expiration ends new registration, not existing sessions or reconnects.
					if _, err := os.Stat(path + ".devices"); errors.Is(err, os.ErrNotExist) {
						_ = os.Remove(path)
					}
				}
				h.entryMu.Unlock()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
