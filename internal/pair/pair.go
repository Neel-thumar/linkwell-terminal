// Package pair connects a phone with this computer through a QR code (PROTOCOL.md, "Pairing").
package pair

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"golang.org/x/crypto/ssh"

	"github.com/Neel-thumar/linkwell-terminal/internal/state"
)

var (
	ErrNotOffered = errors.New("this hub does not offer the terminal yet")
	ErrExpired    = errors.New("the code has expired; run \"linkwell pair\" again")
	ErrBadAnswer  = errors.New("the answer was not made with this QR code; run \"linkwell pair\" again")
)

var b64 = base64.RawURLEncoding

// CheckHub allows plain http only on this computer.
func CheckHub(hub string) (string, error) {
	u, err := url.Parse(strings.TrimRight(hub, "/"))
	if err != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.User != nil {
		return "", fmt.Errorf("not a hub address: %q", hub)
	}
	local := u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return "", errors.New("the hub address must begin with https://")
	}
	return u.String(), nil
}

// Link is one open pairing.
type Link struct {
	URL     string // what the QR code says; it holds a secret
	Expires time.Time

	hub, id, poll string
	secret        []byte
}

// Result is a paired phone. Token is empty when the computer already had its place at the hub.
type Result struct {
	Token, DeviceID string
	Phone           state.Phone
}

var client = &http.Client{Timeout: 90 * time.Second} // a sleeping hub needs up to a minute

func call(ctx context.Context, method, url, bearer string, in, out any) (int, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return 0, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 || out == nil {
		return res.StatusCode, nil
	}
	return res.StatusCode, json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(out)
}

// Start opens a pairing. device is this computer's id at the hub, empty the first time.
func Start(ctx context.Context, hub, name, device string, host ssh.PublicKey) (*Link, error) {
	var r struct {
		ID, Secret       string
		ExpiresInSeconds int
	}
	code, err := call(ctx, "POST", hub+"/api/v1/terminal/links", "", struct{}{}, &r)
	switch {
	case err != nil:
		return nil, fmt.Errorf("the hub did not answer: %w", err)
	case code == 404 || code == 501 || code == 403:
		return nil, ErrNotOffered
	case code == 429:
		return nil, errors.New("too many tries; wait a few minutes")
	case code != 201 || r.ID == "" || r.Secret == "":
		return nil, fmt.Errorf("the hub refused (%d)", code)
	}
	l := &Link{hub: hub, id: r.ID, poll: r.Secret, secret: make([]byte, 32), Expires: time.Now().Add(time.Duration(r.ExpiresInSeconds) * time.Second)}
	rand.Read(l.secret)
	h := sha256.Sum256(host.Marshal())
	l.URL = hub + "/terminal/pair#v=1&l=" + url.QueryEscape(r.ID) + "&s=" + b64.EncodeToString(l.secret) + "&h=" + b64.EncodeToString(h[:]) +
		"&n=" + strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
	if device != "" {
		l.URL += "&d=" + url.QueryEscape(device)
	}
	return l, nil
}

// Wait returns when a phone has answered with the secret of the QR code.
func (l *Link) Wait(ctx context.Context) (Result, error) {
	ctx, cancel := context.WithDeadline(ctx, l.Expires)
	defer cancel()
	for {
		var r struct{ Status, Payload string }
		code, err := call(ctx, "GET", l.hub+"/api/v1/terminal/links/"+url.PathEscape(l.id)+"?wait=25", l.poll, nil, &r)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return Result{}, ErrExpired
		}
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		if err == nil && code == 404 {
			return Result{}, ErrExpired
		}
		if err == nil && code == 200 && r.Status == "ready" {
			return l.finish(ctx, r.Payload)
		}
		if err != nil || code != 200 {
			select { // a moment without internet
			case <-ctx.Done():
			case <-time.After(3 * time.Second):
			}
		}
	}
}

type answer struct {
	Code   string `json:"code,omitempty"`
	Device string `json:"device,omitempty"`
	Key    string `json:"key"`
	Phone  string `json:"phone"`
}

func (l *Link) finish(ctx context.Context, payload string) (Result, error) {
	a, err := unseal(l.secret, payload)
	if err != nil {
		return Result{}, err
	}
	pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(a.Key))
	if err != nil || pk.Type() != ssh.KeyAlgoECDSA256 {
		return Result{}, ErrBadAnswer
	}
	topic, key := WakeLine(l.secret)
	res := Result{DeviceID: a.Device, Phone: state.Phone{
		Name: CleanName(a.Phone, "Phone"), Key: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pk))), WakeTopic: topic, WakeKey: key,
	}}
	if a.Code == "" {
		return res, nil
	}
	var p struct{ Token string }
	code, err := call(ctx, "POST", l.hub+"/api/v1/pair", "", map[string]string{"code": a.Code}, &p)
	if err != nil {
		return Result{}, fmt.Errorf("the hub did not answer: %w", err)
	}
	if code != 200 || p.Token == "" {
		return Result{}, fmt.Errorf("the hub did not accept the phone's code (%d); run \"linkwell pair\" again", code)
	}
	res.Token = p.Token
	if res.DeviceID == "" { // the phone did not say; the token may be allowed to ask
		var me struct{ Device struct{ ID string } }
		if code, err := call(ctx, "GET", l.hub+"/api/v1/devices/me", res.Token, nil, &me); err == nil && code == 200 {
			res.DeviceID = me.Device.ID
		}
	}
	return res, nil
}

// ErrGone: the hub no longer knows this computer (removed in the app, or away for longer than its token lives).
var ErrGone = errors.New("the hub no longer knows this computer; connect it again with: linkwell pair")

// Refresh swaps the hub token for a new one; the old one works for a few minutes more.
func Refresh(ctx context.Context, hub, token string) (string, error) {
	var r struct{ Token string }
	code, err := call(ctx, "POST", hub+"/api/v1/devices/me/token/refresh", token, struct{}{}, &r)
	switch {
	case err != nil:
		return "", err
	case code == 401 || code == 403:
		return "", ErrGone
	case code != 201 && code != 200 || r.Token == "":
		return "", fmt.Errorf("the hub gave no new token (%d)", code)
	}
	return r.Token, nil
}

func gcm(secret []byte) cipher.AEAD {
	c, err := aes.NewCipher(secret)
	if err != nil {
		panic(err) // the secret is always 32 bytes
	}
	g, err := cipher.NewGCM(c)
	if err != nil {
		panic(err)
	}
	return g
}

func unseal(secret []byte, payload string) (a answer, err error) {
	b, err := b64.DecodeString(payload)
	g := gcm(secret)
	if err != nil || len(b) < g.NonceSize() {
		return a, ErrBadAnswer
	}
	plain, err := g.Open(nil, b[:g.NonceSize()], b[g.NonceSize():], nil)
	if err != nil || json.Unmarshal(plain, &a) != nil {
		return a, ErrBadAnswer
	}
	return a, nil
}

func mac(key []byte, text string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(text))
	return m.Sum(nil)
}

// WakeLine is worked out on both sides, so it never travels.
func WakeLine(secret []byte) (topic string, key []byte) {
	return "lw-" + hex.EncodeToString(mac(secret, "linkwell-wake-topic"))[:40], mac(secret, "linkwell-wake-key")
}

// CleanName makes a name safe to print and short.
func CleanName(s, otherwise string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > 40 {
		s = strings.TrimSpace(string(r[:40]))
	}
	if s == "" {
		return otherwise
	}
	return s
}
