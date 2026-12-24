package pair

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/Neel-thumar/linkwell-terminal/internal/relay"
)

func start(t *testing.T, device string) (*Link, url.Values, ssh.PublicKey) {
	s := httptest.NewServer((&relay.Dev{Token: "tok"}).Handler())
	t.Cleanup(s.Close)
	_, k, _ := ed25519.GenerateKey(rand.Reader)
	host, _ := ssh.NewSignerFromKey(k)
	l, err := Start(context.Background(), s.URL, "Ada's laptop", device, host.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	_, frag, _ := strings.Cut(l.URL, "/terminal/pair#")
	q, err := url.ParseQuery(frag)
	if err != nil {
		t.Fatal(err)
	}
	return l, q, host.PublicKey()
}

// reply does what the phone does.
func reply(t *testing.T, l *Link, q url.Values, secret []byte, a answer) {
	g, iv := gcm(secret), make([]byte, 12)
	rand.Read(iv)
	b, _ := json.Marshal(a)
	code, err := call(context.Background(), "PUT", l.hub+"/api/v1/terminal/links/"+q.Get("l"), "tok", map[string]string{"payload": b64.EncodeToString(g.Seal(iv, iv, b, nil))}, nil)
	if err != nil || code != 204 {
		t.Error(code, err)
	}
}

func phoneKey() string {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	p, _ := ssh.NewPublicKey(&k.PublicKey)
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(p)))
}

func TestPairing(t *testing.T) {
	l, q, host := start(t, "")
	if h := sha256.Sum256(host.Marshal()); q.Get("h") != b64.EncodeToString(h[:]) || q.Get("n") != "Ada's laptop" || q.Has("d") {
		t.Fatal(q)
	}
	secret, _ := b64.DecodeString(q.Get("s"))
	key := phoneKey()
	go reply(t, l, q, secret, answer{Code: "ABCD", Device: "dev-1", Key: key, Phone: "My \x1b[31mphone"})
	r, err := l.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	topic, wk := WakeLine(secret)
	if r.Token != "tok" || r.DeviceID != "dev-1" || r.Phone.Key != key || r.Phone.Name != "My [31mphone" || r.Phone.WakeTopic != topic || !bytes.Equal(r.Phone.WakeKey, wk) || len(topic) != 43 {
		t.Fatalf("%+v", r)
	}
}

func TestSecondPhoneNeedsNoCode(t *testing.T) {
	l, q, _ := start(t, "dev-1")
	secret, _ := b64.DecodeString(q.Get("s"))
	reply(t, l, q, secret, answer{Key: phoneKey(), Phone: "P"})
	if r, err := l.Wait(context.Background()); err != nil || r.Token != "" || q.Get("d") != "dev-1" {
		t.Fatal(r, err)
	}
}

func TestWrongSecretAndWrongKey(t *testing.T) {
	l, q, _ := start(t, "")
	reply(t, l, q, make([]byte, 32), answer{Code: "x", Key: phoneKey()})
	if _, err := l.Wait(context.Background()); !errors.Is(err, ErrBadAnswer) {
		t.Fatal(err)
	}
	l, q, host := start(t, "")
	secret, _ := b64.DecodeString(q.Get("s"))
	reply(t, l, q, secret, answer{Code: "x", Key: string(ssh.MarshalAuthorizedKey(host))})
	if _, err := l.Wait(context.Background()); !errors.Is(err, ErrBadAnswer) {
		t.Fatal(err)
	}
}

func TestOldHub(t *testing.T) {
	s := httptest.NewServer(http.NotFoundHandler())
	defer s.Close()
	_, _, host := start(t, "")
	if _, err := Start(context.Background(), s.URL, "n", "", host); !errors.Is(err, ErrNotOffered) {
		t.Fatal(err)
	}
}

func TestCheckHub(t *testing.T) {
	for h, ok := range map[string]bool{"https://a.example": true, "https://a.example/": true, "http://127.0.0.1:3900": true, "http://a.example": false, "a.example": false, "https://u@a.example": false} {
		if _, err := CheckHub(h); (err == nil) != ok {
			t.Error(h, err)
		}
	}
}

func TestQRFits(t *testing.T) {
	l, _, _ := start(t, "0197a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b")
	s, err := QR(l.URL)
	if err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	if w := len([]rune(rows[0])) - len("\x1b[38;2;0;0;0;48;2;255;255;255m\x1b[0m"); w > 80 {
		t.Fatal("too wide", w)
	}
}

// The same values stand in the app's PairingTest.kt: both sides must work out the same wake line.
func TestWakeLineIsTheAppsToo(t *testing.T) {
	secret := make([]byte, 32)
	for i := range secret {
		secret[i] = byte(i)
	}
	topic, key := WakeLine(secret)
	if topic != "lw-52d94455835ab0f5a6324e6e7d740c39149f8e9d" || b64.EncodeToString(key) != "GIzdJvuR8HF_CGNiklc0fE6kW2Mmols7WyTgLjIsZx8" {
		t.Fatal(topic, b64.EncodeToString(key))
	}
}
