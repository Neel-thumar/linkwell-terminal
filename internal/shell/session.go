// Package shell keeps real shells running in pseudo-terminals, with or without a phone watching.
package shell

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

const (
	MaxSessions = 8
	// KeepBytes is how much of the last output a returning phone gets again.
	KeepBytes = 1 << 20
)

var ErrTooMany = errors.New("too many open terminals")

// Size of the phone's screen in characters.
type Size struct{ Cols, Rows uint16 }

func (s Size) ws() *pty.Winsize {
	if s.Cols == 0 || s.Rows == 0 {
		s = Size{80, 24}
	}
	return &pty.Winsize{Cols: s.Cols, Rows: s.Rows}
}

// Session is one shell. It outlives the connection that opened it.
type Session struct {
	ID   string
	ptmx *os.File
	cmd  *exec.Cmd
	done chan struct{}
	code int

	started time.Time
	name    string // guarded by the Manager

	// out orders everything that goes to the watcher: replay first, then live output.
	out  sync.Mutex
	ring ring

	mu      sync.Mutex
	watcher io.WriteCloser
	size    Size
	closed  bool // ptmx, guarded by mu
}

func (s *Session) pump() {
	buf := make([]byte, 32*1024)
	for {
		n, err := s.ptmx.Read(buf)
		if n > 0 {
			s.out.Lock()
			s.ring.add(buf[:n])
			if w := s.current(); w != nil {
				// A slow phone slows the program down, as a slow terminal does. A dead one is closed by its keepalive.
				if _, werr := w.Write(buf[:n]); werr != nil {
					s.Detach(w)
				}
			}
			s.out.Unlock()
		}
		if err != nil {
			return // EIO: the shell and everything it started have closed the terminal
		}
	}
}

func (s *Session) current() io.WriteCloser {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.watcher
}

// Attach shows the session on w: the last output again, then live. An earlier watcher is closed.
func (s *Session) Attach(w io.WriteCloser, size Size, again bool) error {
	s.mu.Lock()
	old := s.watcher
	s.watcher = nil
	s.mu.Unlock()
	if old != nil {
		old.Close() // also frees a pump that waits for it
	}
	s.out.Lock()
	defer s.out.Unlock()
	if again {
		if _, err := w.Write(s.ring.replay()); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.watcher = w
	s.mu.Unlock()
	if again && size.Rows > 1 {
		// Two different sizes make full-screen programs draw everything anew.
		s.Resize(Size{size.Cols, size.Rows - 1})
	}
	s.Resize(size)
	return nil
}

// Detach leaves the shell running without w.
func (s *Session) Detach(w io.WriteCloser) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.watcher == w {
		s.watcher = nil
	}
}

func (s *Session) Resize(size Size) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.size = size
	if !s.closed { // it uses the bare descriptor, which may belong to something else after Close
		_ = pty.Setsize(s.ptmx, size.ws())
	}
}

func (s *Session) Write(b []byte) (int, error) { return s.ptmx.Write(b) }

// Done is closed when the shell has ended; ExitCode is valid after that.
func (s *Session) Done() <-chan struct{} { return s.done }
func (s *Session) ExitCode() int         { return s.code }

// Manager holds the running sessions.
type Manager struct {
	Shell string // empty: the user's own
	mu    sync.Mutex
	all   map[string]*Session
}

// Open returns the session called id, or starts it. again: it was already running.
func (m *Manager) Open(id, term string, size Size) (s *Session, again bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.all[id]; s != nil {
		return s, true, nil
	}
	if len(m.all) >= MaxSessions {
		return nil, false, ErrTooMany
	}
	sh := m.Shell
	if sh == "" {
		sh = userShell()
	}
	if sh == "" {
		sh = "/bin/sh"
	}
	cmd := exec.Command(sh)
	cmd.Args[0] = "-" + filepath.Base(sh) // a login shell, so PATH and the like are the user's
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	if term == "" {
		term = "xterm-256color"
	}
	cmd.Env = append(environ(), "TERM="+term, "COLORTERM=truecolor", "LINKWELL_SESSION="+id)
	f, err := pty.StartWithSize(cmd, size.ws())
	if err != nil {
		return nil, false, err
	}
	s = &Session{ID: id, ptmx: f, cmd: cmd, done: make(chan struct{}), size: size, started: time.Now()}
	if m.all == nil {
		m.all = map[string]*Session{}
	}
	m.all[id] = s
	pumped := make(chan struct{})
	go func() { s.pump(); close(pumped) }()
	go func() {
		err := cmd.Wait()
		select { // the last output first
		case <-pumped:
		case <-time.After(500 * time.Millisecond): // a background job still holds the terminal
		}
		s.code = exitCode(err)
		m.mu.Lock()
		delete(m.all, id)
		m.mu.Unlock()
		close(s.done)
		s.mu.Lock()
		s.closed = true
		f.Close()
		s.mu.Unlock()
	}()
	return s, false, nil
}

func (m *Manager) Count() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.all) }

// CloseAll hangs up every shell, as closing a terminal window does.
func (m *Manager) CloseAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.all {
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGHUP)
	}
}

func exitCode(err error) int {
	var e *exec.ExitError
	if errors.As(err, &e) {
		if st, ok := e.Sys().(syscall.WaitStatus); ok && st.Signaled() {
			return 128 + int(st.Signal())
		}
		return e.ExitCode()
	}
	if err != nil {
		return 1
	}
	return 0
}
