package relay

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// Dev is a stand-in for the hub's relay, for tests and the proof. One token for both sides, one computer.
type Dev struct {
	Token string
	Bytes atomic.Int64 // passed to phones

	mu      sync.Mutex
	host    *websocket.Conn
	here    chan struct{} // closed while a computer is connected
	pending map[string]chan *websocket.Conn
	links   map[string]*devLink
}

type devLink struct {
	secret, payload string
	ready           chan struct{}
}

func (d *Dev) Handler() http.Handler {
	d.here, d.pending = make(chan struct{}), map[string]chan *websocket.Conn{}
	m := http.NewServeMux()
	m.HandleFunc("GET /api/v1/terminal/host", d.guard(d.waitHost))
	m.HandleFunc("GET /api/v1/terminal/connect/{device}", d.guard(d.phone))
	m.HandleFunc("GET /api/v1/terminal/stream/{id}", d.guard(d.stream))
	d.links = map[string]*devLink{}
	m.HandleFunc("POST /api/v1/terminal/links", d.newLink)
	m.HandleFunc("PUT /api/v1/terminal/links/{id}", d.putLink)
	m.HandleFunc("GET /api/v1/terminal/links/{id}", d.getLink)
	m.HandleFunc("POST /api/v1/pair", func(w http.ResponseWriter, _ *http.Request) { // any code is good
		answer(w, 200, map[string]any{"deviceName": "dev", "token": d.Token, "scopes": []string{"terminal:host"}, "expiresAt": time.Now().Add(time.Hour)})
	})
	m.HandleFunc("POST /api/v1/devices/me/token/refresh", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+d.Token {
			http.Error(w, "no", 401)
			return
		}
		answer(w, 201, map[string]any{"token": d.Token})
	})
	return m
}

func answer(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (d *Dev) newLink(w http.ResponseWriter, _ *http.Request) {
	id, l := rand.Text(), &devLink{secret: rand.Text(), ready: make(chan struct{})}
	d.mu.Lock()
	d.links[id] = l
	d.mu.Unlock()
	answer(w, 201, map[string]any{"id": id, "secret": l.secret, "expiresInSeconds": 600})
}

func (d *Dev) putLink(w http.ResponseWriter, r *http.Request) {
	var b struct{ Payload string }
	if r.Header.Get("Authorization") != "Bearer "+d.Token {
		http.Error(w, "no", 401)
		return
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&b) != nil || b.Payload == "" {
		http.Error(w, "bad", 400)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	l := d.links[r.PathValue("id")]
	if l == nil || l.payload != "" {
		http.Error(w, "gone", 404)
		return
	}
	l.payload = b.Payload
	close(l.ready)
	w.WriteHeader(204)
}

func (d *Dev) getLink(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	l := d.links[r.PathValue("id")]
	d.mu.Unlock()
	if l == nil || r.Header.Get("Authorization") != "Bearer "+l.secret {
		http.Error(w, "gone", 404)
		return
	}
	s, _ := strconv.Atoi(r.URL.Query().Get("wait"))
	select {
	case <-l.ready:
		answer(w, 200, map[string]string{"status": "ready", "payload": l.payload})
	case <-time.After(time.Duration(min(max(s, 0), 25)) * time.Second):
		answer(w, 200, map[string]string{"status": "waiting"})
	case <-r.Context().Done():
	}
}

func (d *Dev) guard(f func(context.Context, *websocket.Conn, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+d.Token {
			http.Error(w, "no", 401)
			return
		}
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
		if err != nil {
			return
		}
		c.SetReadLimit(1 << 20)
		f(r.Context(), c, r)
	}
}

func (d *Dev) waitHost(ctx context.Context, c *websocket.Conn, _ *http.Request) {
	d.mu.Lock()
	if d.host != nil {
		d.host.CloseNow()
	} else {
		close(d.here)
	}
	d.host = c
	d.mu.Unlock()
	c.Read(ctx) // it sends nothing; this ends with the line
	d.mu.Lock()
	if d.host == c {
		d.host, d.here = nil, make(chan struct{})
	}
	d.mu.Unlock()
}

func (d *Dev) phone(ctx context.Context, c *websocket.Conn, _ *http.Request) {
	defer c.CloseNow()
	d.mu.Lock()
	here := d.here
	d.mu.Unlock()
	select { // the computer may be waking up
	case <-here:
	case <-time.After(60 * time.Second):
		c.Close(4404, "computer not reachable")
		return
	case <-ctx.Done():
		return
	}
	id, ch := rand.Text(), make(chan *websocket.Conn, 1)
	d.mu.Lock()
	host := d.host
	d.pending[id] = ch
	d.mu.Unlock()
	defer func() { d.mu.Lock(); delete(d.pending, id); d.mu.Unlock() }()
	if host == nil {
		c.Close(4404, "computer not reachable")
		return
	}
	b, _ := json.Marshal(map[string]string{"type": "open", "id": id})
	if host.Write(ctx, websocket.MessageText, b) != nil {
		c.Close(4404, "computer not reachable")
		return
	}
	select {
	case s := <-ch:
		defer s.CloseNow()
		ctx, cancel := context.WithCancel(ctx)
		go func() { defer cancel(); pass(ctx, s, c, nil) }()
		pass(ctx, c, s, &d.Bytes)
		cancel()
	case <-time.After(15 * time.Second):
		c.Close(4404, "computer not reachable")
	}
}

// pass copies whole frames; a slow reader makes the writer wait, nothing piles up here.
func pass(ctx context.Context, to, from *websocket.Conn, count *atomic.Int64) {
	for {
		t, b, err := from.Read(ctx)
		if err != nil {
			return
		}
		if count != nil {
			count.Add(int64(len(b)))
		}
		if to.Write(ctx, t, b) != nil {
			return
		}
	}
}

func (d *Dev) stream(ctx context.Context, c *websocket.Conn, r *http.Request) {
	d.mu.Lock()
	ch := d.pending[r.PathValue("id")]
	delete(d.pending, r.PathValue("id"))
	d.mu.Unlock()
	if ch == nil {
		c.Close(4404, "gone")
		return
	}
	ch <- c
	<-ctx.Done()
}
