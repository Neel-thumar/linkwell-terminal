// Package relay is the computer's side of the hub's terminal relay: one waiting line, and one line per phone.
package relay

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/coder/websocket"
)

type Host struct {
	Hub   string // https://...
	Token string
	// Serve handles one phone's byte stream until it ends.
	Serve func(net.Conn)
}

func (h *Host) dial(ctx context.Context, path string) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second) // a sleeping hub needs up to a minute
	defer cancel()
	c, _, err := websocket.Dial(ctx, h.Hub+"/api/v1/terminal/"+path, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + h.Token}}, CompressionMode: websocket.CompressionDisabled,
	})
	return c, err
}

// Wait connects and serves phones until the line breaks or ctx ends. ready is called once connected.
func (h *Host) Wait(ctx context.Context, ready func()) error {
	c, err := h.dial(ctx, "host")
	if err != nil {
		return err
	}
	defer c.CloseNow()
	ready()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go KeepAlive(ctx, c)
	for {
		_, b, err := c.Read(ctx)
		if err != nil {
			return err
		}
		var m struct{ Type, ID string }
		if json.Unmarshal(b, &m) == nil && m.Type == "open" && m.ID != "" {
			go h.stream(m.ID)
		}
	}
}

func (h *Host) stream(id string) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, err := h.dial(ctx, "stream/"+url.PathEscape(id))
	if err != nil {
		return
	}
	c.SetReadLimit(1 << 20)
	go KeepAlive(ctx, c)
	h.Serve(websocket.NetConn(ctx, c, websocket.MessageBinary))
}

// KeepAlive closes c when the other end stops answering, so a phone that vanished does not hold a session.
func KeepAlive(ctx context.Context, c *websocket.Conn) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := c.Ping(p)
			cancel()
			if err != nil {
				c.CloseNow()
				return
			}
		}
	}
}
