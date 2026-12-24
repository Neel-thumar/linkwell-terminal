// Package sshd is the SSH server inside linkwell. It never listens on a port: it is given connections.
package sshd

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Neel-thumar/linkwell-terminal/internal/shell"
	"golang.org/x/crypto/ssh"
)

// SessionEnv names the terminal to open or return to; the phone sends it as an SSH "env" request.
const SessionEnv = "LINKWELL_SESSION"

var goodID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type Server struct {
	Shells *shell.Manager
	Log    *slog.Logger
	// Connected is told the phone's name (optional).
	Connected func(phone string)
	config    *ssh.ServerConfig
	trusted   func(ssh.PublicKey) (string, bool)
	mu        sync.Mutex
	open      map[*ssh.ServerConn]ssh.PublicKey
}

// New makes a server that lets in only keys that trusted accepts (returns the phone's name).
func New(host ssh.Signer, shells *shell.Manager, log *slog.Logger, trusted func(ssh.PublicKey) (string, bool)) *Server {
	c := &ssh.ServerConfig{
		ServerVersion: "SSH-2.0-LinkWell",
		MaxAuthTries:  3,
		PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if name, ok := trusted(k); ok {
				return &ssh.Permissions{Extensions: map[string]string{"phone": name, "key": string(k.Marshal())}}, nil
			}
			return nil, errors.New("unknown phone")
		},
	}
	c.AddHostKey(host)
	return &Server{Shells: shells, Log: log, config: c, trusted: trusted, open: map[*ssh.ServerConn]ssh.PublicKey{}}
}

// Serve speaks SSH on c until it ends.
func (s *Server) Serve(c net.Conn) error {
	defer c.Close()
	late := time.AfterFunc(30*time.Second, func() { c.Close() })
	conn, chans, reqs, err := ssh.NewServerConn(c, s.config)
	late.Stop()
	if err != nil {
		return err
	}
	defer conn.Close()
	key, err := ssh.ParsePublicKey([]byte(conn.Permissions.Extensions["key"]))
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.open[conn] = key
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.open, conn); s.mu.Unlock() }()
	if _, ok := s.trusted(key); !ok {
		return errors.New("phone was removed")
	}
	if s.Connected != nil {
		s.Connected(conn.Permissions.Extensions["phone"])
	}
	s.Log.Info("phone connected", "phone", conn.Permissions.Extensions["phone"])
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			nc.Reject(ssh.UnknownChannelType, "only terminals")
			continue
		}
		ch, rs, err := nc.Accept()
		if err != nil {
			return err
		}
		go s.terminal(ch, rs)
	}
	s.Log.Info("phone left", "phone", conn.Permissions.Extensions["phone"])
	return nil
}

// Recheck cuts the connections of phones that are no longer trusted.
func (s *Server) Recheck() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c, k := range s.open {
		if _, ok := s.trusted(k); !ok {
			go c.Close()
		}
	}
}

type ptyReq struct {
	Term                 string
	Cols, Rows, PxW, PxH uint32
	Modes                string
}
type sizeReq struct{ Cols, Rows, PxW, PxH uint32 }

func size(c, r uint32) shell.Size {
	return shell.Size{Cols: uint16(min(c, 1000)), Rows: uint16(min(r, 1000))}
}

func (s *Server) terminal(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	id, term, sz := "main", "", shell.Size{}
	var ses *shell.Session
	for r := range reqs {
		ok := false
		switch r.Type {
		case "env":
			var e struct{ Name, Value string }
			if ssh.Unmarshal(r.Payload, &e) == nil && e.Name == SessionEnv && goodID.MatchString(e.Value) && ses == nil {
				id, ok = e.Value, true
			}
		case "pty-req":
			var p ptyReq
			if ssh.Unmarshal(r.Payload, &p) == nil {
				term, sz, ok = p.Term, size(p.Cols, p.Rows), true
			}
		case "window-change":
			var p sizeReq
			if ssh.Unmarshal(r.Payload, &p) == nil {
				sz, ok = size(p.Cols, p.Rows), true
				if ses != nil {
					ses.Resize(sz)
				}
			}
		case "exec": // never a program: only the few words of manage
			var e struct{ Line string }
			if ses != nil || ssh.Unmarshal(r.Payload, &e) != nil {
				break
			}
			out, known := s.manage(e.Line)
			r.Reply(known, nil)
			if known {
				ch.Write(out)
				ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
			}
			return
		case "shell":
			if ses != nil {
				break
			}
			opened, again, err := s.Shells.Open(id, term, sz)
			if err != nil {
				s.Log.Error("no terminal", "err", err)
				break
			}
			ses, ok = opened, true
			r.Reply(true, nil)
			go s.join(ch, ses, sz, again)
			continue
		}
		if r.WantReply {
			r.Reply(ok, nil)
		}
	}
	if ses != nil {
		ses.Detach(ch)
	}
}

func (s *Server) join(ch ssh.Channel, ses *shell.Session, sz shell.Size, again bool) {
	defer ch.Close()
	if err := ses.Attach(ch, sz, again); err != nil {
		return
	}
	defer ses.Detach(ch)
	typed := make(chan struct{})
	go func() { io.Copy(ses, ch); close(typed) }()
	select {
	case <-ses.Done():
		ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{uint32(ses.ExitCode())}))
	case <-typed:
	}
}

// manage answers "terminals", "kill <id>" and "rename <id> <name>" with the list of terminals afterwards.
func (s *Server) manage(line string) ([]byte, bool) {
	word, rest, _ := strings.Cut(line, " ")
	id, name, _ := strings.Cut(rest, " ")
	switch word {
	case "terminals":
	case "kill":
		if ses := s.Shells.Get(id); ses != nil && s.Shells.Kill(id) {
			select { // so that the list no longer has it
			case <-ses.Done():
			case <-time.After(3 * time.Second):
			}
		}
	case "rename":
		s.Shells.Rename(id, name)
	default:
		return nil, false
	}
	b, err := json.Marshal(s.Shells.List())
	return b, err == nil
}
