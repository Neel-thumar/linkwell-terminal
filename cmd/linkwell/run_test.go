package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"

	"github.com/Neel-thumar/linkwell-terminal/internal/relay"
	"github.com/Neel-thumar/linkwell-terminal/internal/state"
)

// The real program: a phone is added, removed, and shut out by pause while it runs.
func TestRunFollowsTheConfig(t *testing.T) {
	bin, home := filepath.Join(t.TempDir(), "linkwell"), t.TempDir()
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	env := append(os.Environ(), "LINKWELL_HOME="+home, "SHELL=/bin/sh", "PATH=/nowhere") // no desktop notifications
	cli := func(args ...string) string {
		c := exec.Command(bin, args...)
		c.Env = env
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatal(args, err, string(out))
		}
		return string(out)
	}
	web := httptest.NewServer((&relay.Dev{Token: "t"}).Handler())
	defer web.CloseClientConnections()
	log, _ := os.Create(filepath.Join(t.TempDir(), "log"))
	p := exec.Command(bin, "run")
	p.Env, p.Stderr = env, log
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		p.Process.Signal(os.Interrupt)
		if err := p.Wait(); err != nil {
			t.Error(err)
		}
		if b, _ := os.ReadFile(log.Name()); t.Failed() || strings.Contains(string(b), "Bearer") {
			t.Log(string(b))
		}
	}()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	phone, _ := ssh.NewSignerFromKey(k)
	try := func() (*ssh.Client, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		c, _, err := websocket.Dial(ctx, web.URL+"/api/v1/terminal/connect/x", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer t"}}})
		if err != nil {
			return nil, err
		}
		end := time.AfterFunc(5*time.Second, func() { c.CloseNow() })
		conn, chans, reqs, err := ssh.NewClientConn(websocket.NetConn(context.Background(), c, websocket.MessageBinary), "", &ssh.ClientConfig{
			User: "x", Auth: []ssh.AuthMethod{ssh.PublicKeys(phone)}, HostKeyCallback: ssh.InsecureIgnoreHostKey(), // the key is not what is tested
		})
		end.Stop()
		if err != nil {
			return nil, err
		}
		return ssh.NewClient(conn, chans, reqs), nil
	}
	cut := func(c *ssh.Client, why string) {
		t.Helper()
		gone := make(chan struct{})
		go func() { c.Wait(); close(gone) }()
		select {
		case <-gone:
		case <-time.After(6 * time.Second):
			t.Fatal("still connected after", why)
		}
	}
	add := func() {
		if err := state.Change(home, func(c *state.Config) error {
			c.Hub, c.Token, c.WakeServer = web.URL, "t", "http://127.0.0.1:1"
			c.AddPhone(state.Phone{Name: "Pixel", Key: string(ssh.MarshalAuthorizedKey(phone.PublicKey()))})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(300 * time.Millisecond)
	if s := cli("status"); !strings.Contains(s, "waiting for the first phone") {
		t.Fatal(s)
	}
	add()
	c, err := try()
	if err != nil {
		t.Fatal(err)
	}
	if s := cli("status"); !strings.Contains(s, "connected to the hub") || !strings.Contains(s, "Pixel") {
		t.Fatal(s)
	}
	cli("pause")
	cut(c, "pause")
	cli("resume")
	time.Sleep(look + 200*time.Millisecond)
	if c, err = try(); err != nil {
		t.Fatal("after resume:", err)
	}
	cli("remove-phone", "pixel")
	cut(c, "remove-phone")
	if _, err := try(); err == nil {
		t.Fatal("a removed phone got in")
	}
	two := exec.Command(bin, "run")
	two.Env = env
	if out, err := two.CombinedOutput(); err == nil || !strings.Contains(string(out), "already running") {
		t.Fatal("two at once", string(out))
	}
}

func TestUnitPath(t *testing.T) {
	if s := unitText(`/home/a b/100%/linkwell`); !strings.Contains(s, `ExecStart="/home/a b/100%%/linkwell" run`) {
		t.Fatal(s)
	}
}

func TestTokenIsRenewed(t *testing.T) {
	web := httptest.NewServer((&relay.Dev{Token: "t"}).Handler())
	defer web.Close()
	dir := t.TempDir()
	c := state.Config{Hub: web.URL, Token: "t", DeviceID: "d", TokenSince: time.Now().Add(-renewAfter - time.Hour)}
	if err := state.Save(dir, c); err != nil {
		t.Fatal(err)
	}
	keepToken(t.Context(), dir, c, slog.New(slog.DiscardHandler), func(s string) { t.Error(s) })
	if n, err := state.Load(dir); err != nil || time.Since(n.TokenSince) > time.Minute || n.Token != "t" {
		t.Fatal(n.TokenSince, err)
	}
	c.Token = "removed in the app"
	said := ""
	keepToken(t.Context(), dir, c, slog.New(slog.DiscardHandler), func(s string) { said = s })
	if !strings.Contains(said, "linkwell pair") {
		t.Fatal(said)
	}
}
