package shell

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/sys/unix"
)

// Info is one line in the phone's list of terminals.
type Info struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`    // given by the user
	Running string `json:"running,omitempty"` // the program in front: "bash", "vim"
	Folder  string `json:"folder,omitempty"`
	Started int64  `json:"started"` // ms
	Watched bool   `json:"watched"` // a phone shows it now
}

// front is the process group that gets the keys, 0 if unknown.
func (s *Session) front() int {
	c, err := s.ptmx.SyscallConn()
	if err != nil {
		return 0
	}
	g := 0
	_ = c.Control(func(fd uintptr) { g, _ = unix.IoctlGetInt(int(fd), unix.TIOCGPGRP) })
	return g
}

// List has the oldest terminal first, so tabs keep their places.
func (m *Manager) List() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	all := make([]Info, 0, len(m.all))
	for _, s := range m.all {
		i := Info{ID: s.ID, Name: s.name, Started: s.started.UnixMilli(), Watched: s.current() != nil}
		if g := s.front(); g > 0 {
			b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/comm", g))
			i.Running = strings.TrimSpace(string(b))
		}
		i.Folder, _ = os.Readlink(fmt.Sprintf("/proc/%d/cwd", s.cmd.Process.Pid))
		all = append(all, i)
	}
	slices.SortFunc(all, func(a, b Info) int {
		if a.Started != b.Started {
			return int(a.Started - b.Started)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return all
}

// Rename gives a terminal a name; an empty one takes it away.
func (m *Manager) Rename(id, name string) bool {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name))
	if r := []rune(name); len(r) > 40 {
		name = string(r[:40])
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.all[id]
	if s != nil {
		s.name = name
	}
	return s != nil
}

// Kill ends a terminal and the program in it: first as closing a window does, after two seconds by force.
func (m *Manager) Kill(id string) bool {
	m.mu.Lock()
	s := m.all[id]
	m.mu.Unlock()
	if s == nil {
		return false
	}
	shell := s.cmd.Process.Pid
	hit := func(sig syscall.Signal) {
		if g := s.front(); g > 0 && g != shell {
			_ = syscall.Kill(-g, sig)
		}
		_ = syscall.Kill(-shell, sig)
	}
	hit(syscall.SIGHUP)
	go func() {
		select {
		case <-s.done:
		case <-time.After(2 * time.Second):
			hit(syscall.SIGKILL)
		}
	}()
	return true
}

func (m *Manager) Get(id string) *Session { m.mu.Lock(); defer m.mu.Unlock(); return m.all[id] }
