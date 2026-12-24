package sshd

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"

	"github.com/Neel-thumar/linkwell-terminal/internal/relay"
	"github.com/Neel-thumar/linkwell-terminal/internal/shell"
)

func key(t testing.TB) ssh.Signer {
	_, k, _ := ed25519.GenerateKey(rand.Reader)
	s, err := ssh.NewSignerFromKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type rig struct {
	url         string
	host, phone ssh.Signer
	shells      *shell.Manager
	srv         *Server
	removed     atomic.Bool
}

func setup(t testing.TB) *rig {
	r := &rig{host: key(t), phone: key(t), shells: &shell.Manager{Shell: "/bin/sh"}}
	srv := New(r.host, r.shells, slog.New(slog.DiscardHandler), func(k ssh.PublicKey) (string, bool) {
		return "p", !r.removed.Load() && bytes.Equal(k.Marshal(), r.phone.PublicKey().Marshal())
	})
	r.srv = srv
	web := httptest.NewServer((&relay.Dev{Token: "t"}).Handler())
	r.url = web.URL
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	h := &relay.Host{Hub: web.URL, Token: "t", Serve: func(c net.Conn) { srv.Serve(c) }}
	go h.Wait(ctx, func() { close(ready) })
	<-ready
	t.Cleanup(func() { r.shells.CloseAll(); cancel(); web.CloseClientConnections() })
	return r
}

func (r *rig) dial(t testing.TB, as ssh.Signer) (*ssh.Client, error) {
	c, _, err := websocket.Dial(context.Background(), r.url+"/api/v1/terminal/connect/x", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer t"}}})
	if err != nil {
		t.Fatal(err)
	}
	c.SetReadLimit(1 << 20)
	conn, chans, reqs, err := ssh.NewClientConn(websocket.NetConn(context.Background(), c, websocket.MessageBinary), "", &ssh.ClientConfig{
		User: "x", Auth: []ssh.AuthMethod{ssh.PublicKeys(as)}, HostKeyCallback: ssh.FixedHostKey(r.host.PublicKey()),
	})
	if err != nil {
		return nil, err
	}
	return ssh.NewClient(conn, chans, reqs), nil
}

type screen struct {
	mu sync.Mutex
	b  bytes.Buffer
	n  int
}

func (s *screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n += len(p)
	return s.b.Write(p)
}
func (s *screen) wait(t testing.TB, want string) {
	t.Helper()
	from := 0 // look only at what is new, or megabytes take forever
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		s.mu.Lock()
		b := s.b.Bytes()
		ok := bytes.Contains(b[from:], []byte(want))
		from = max(0, len(b)-len(want))
		s.mu.Unlock()
		if ok {
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t.Fatalf("never saw %q in %.500q", want, s.b.String())
}

func open(t testing.TB, c *ssh.Client, id string) (*ssh.Session, io.Writer, *screen) {
	s, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	out := &screen{}
	s.Stdout = out
	in, _ := s.StdinPipe()
	if err := s.Setenv(SessionEnv, id); err != nil {
		t.Fatal(err)
	}
	if err := s.RequestPty("xterm-256color", 24, 80, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Shell(); err != nil {
		t.Fatal(err)
	}
	return s, in, out
}

func TestUnknownPhoneIsRefused(t *testing.T) {
	t.Parallel()
	_, err := setup(t).dial(t, key(t))
	if err == nil {
		t.Fatal("a phone that was never paired got in")
	}
}

func TestShellSizeCtrlCExit(t *testing.T) {
	t.Parallel()
	r := setup(t)
	c, err := r.dial(t, r.phone)
	if err != nil {
		t.Fatal(err)
	}
	s, in, out := open(t, c, "a")
	io.WriteString(in, "tty; stty size; echo $TERM\n")
	out.wait(t, "/dev/pts/")
	out.wait(t, "24 80")
	out.wait(t, "\nxterm-256color")
	s.WindowChange(40, 100)
	io.WriteString(in, "stty size\n")
	out.wait(t, "40 100")
	io.WriteString(in, "sleep 60; echo not-$((1+1))\n")
	time.Sleep(200 * time.Millisecond)
	io.WriteString(in, "\x03echo after-$((2+3))\n")
	out.wait(t, "after-5")
	io.WriteString(in, "exit 7\n")
	if e, ok := s.Wait().(*ssh.ExitError); !ok || e.ExitStatus() != 7 {
		t.Fatal("exit code lost")
	}
}

func TestKeepsRunningWithoutPhone(t *testing.T) {
	t.Parallel()
	r := setup(t)
	c, _ := r.dial(t, r.phone)
	_, in, out := open(t, c, "k")
	io.WriteString(in, "X=still; echo here-$((1+1)); (sleep 1; echo done-$((4+4))) &\n")
	out.wait(t, "here-2")
	c.Close()
	time.Sleep(1300 * time.Millisecond)
	c, err := r.dial(t, r.phone)
	if err != nil {
		t.Fatal(err)
	}
	_, in, out = open(t, c, "k")
	out.wait(t, "here-2") // earlier output
	out.wait(t, "done-8") // printed while nobody watched
	io.WriteString(in, "echo $X-$((3+3))\n")
	out.wait(t, "still-6")
	if r.shells.Count() != 1 {
		t.Fatal("a second shell was started")
	}
}

func TestSecondPhoneTakesOverWhileFlooded(t *testing.T) {
	t.Parallel()
	r := setup(t)
	c, _ := r.dial(t, r.phone)
	_, in, out := open(t, c, "f")
	io.WriteString(in, "yes flood\n")
	out.wait(t, "flood\r\nflood")
	c2, _ := r.dial(t, r.phone)
	_, in2, out2 := open(t, c2, "f")
	out2.wait(t, "flood\r\nflood")
	io.WriteString(in2, "\x03")
	time.Sleep(300 * time.Millisecond)
	io.WriteString(in2, "echo calm-$((5+5))\n")
	out2.wait(t, "calm-10")
}

func TestTenMegabytesArriveWhole(t *testing.T) {
	t.Parallel()
	r := setup(t)
	c, _ := r.dial(t, r.phone)
	_, in, out := open(t, c, "m")
	begin := time.Now()
	io.WriteString(in, "stty -onlcr; head -c 10000000 /dev/zero | tr '\\0' x; echo; echo end-$((6+6))\n")
	out.wait(t, "end-12")
	out.mu.Lock()
	defer out.mu.Unlock()
	if n := bytes.Count(out.b.Bytes(), []byte("x")); n < 10_000_000 {
		t.Fatalf("only %d", n)
	}
	t.Logf("10 MB in %v", time.Since(begin))
}

func ask(t testing.TB, c *ssh.Client, line string) []shell.Info {
	t.Helper()
	s, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Output(line)
	if err != nil {
		t.Fatal(line, err)
	}
	var l []shell.Info
	if err := json.Unmarshal(b, &l); err != nil {
		t.Fatal(err)
	}
	return l
}

func TestManyTerminals(t *testing.T) {
	t.Parallel()
	r := setup(t)
	c, _ := r.dial(t, r.phone)
	_, in1, out1 := open(t, c, "one")
	s2, in2, out2 := open(t, c, "two")
	io.WriteString(in1, "N=first; cd /tmp; echo r-$((1+1))\n")
	out1.wait(t, "r-2")
	io.WriteString(in2, "echo r-$((1+2)); trap '' HUP; sleep 77\n") // ignores the polite end
	out2.wait(t, "r-3")
	time.Sleep(200 * time.Millisecond)
	l := ask(t, c, "terminals")
	if len(l) != 2 || l[0].ID != "one" || l[0].Folder != "/tmp" || l[1].Running != "sleep" || !l[1].Watched {
		t.Fatalf("%+v", l)
	}
	if l = ask(t, c, "rename one My build\x1b"); l[0].Name != "My build" {
		t.Fatalf("%+v", l)
	}
	if l = ask(t, c, "kill two"); len(l) != 1 || l[0].ID != "one" {
		t.Fatalf("%+v", l)
	}
	s2.Wait()
	io.WriteString(in1, "echo $N-$((2+2))\n") // the other one never noticed
	out1.wait(t, "first-4")
	s, _ := c.NewSession()
	if s.Run("id") == nil {
		t.Fatal("ran a program without a terminal")
	}
}

func TestRemovedPhoneIsCut(t *testing.T) {
	t.Parallel()
	r := setup(t)
	c, _ := r.dial(t, r.phone)
	_, in, out := open(t, c, "x")
	io.WriteString(in, "echo r-$((1+1))\n")
	out.wait(t, "r-2")
	r.removed.Store(true)
	r.srv.Recheck()
	gone := make(chan struct{})
	go func() { c.Wait(); close(gone) }()
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("still connected")
	}
	if _, err := r.dial(t, r.phone); err == nil {
		t.Fatal("got in again")
	}
}
