// Package state is what linkwell remembers: its host key, its hub, and the phones it trusts.
package state

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
)

type Phone struct {
	Name string `json:"name"`
	Key  string `json:"key"` // authorized_keys form
	// The wake line this phone uses; the phone works out the same two values.
	WakeTopic string `json:"wakeTopic,omitempty"`
	WakeKey   []byte `json:"wakeKey,omitempty"`
}

type Config struct {
	Hub        string    `json:"hub"`
	Token      string    `json:"token"`
	DeviceID   string    `json:"deviceId,omitempty"`  // this computer at the hub
	TokenSince time.Time `json:"tokenSince,omitzero"` // it runs out after 90 days, so run renews it
	Paused     bool      `json:"paused,omitempty"`
	WakeServer string    `json:"wakeServer"`
	// Only dev-setup uses these two; paired phones have their own.
	WakeTopic string  `json:"wakeTopic,omitempty"`
	WakeKey   []byte  `json:"wakeKey,omitempty"`
	Phones    []Phone `json:"phones"`
}

func Dir() (string, error) {
	d := os.Getenv("LINKWELL_HOME")
	if d == "" {
		c, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		d = filepath.Join(c, "linkwell")
	}
	return d, os.MkdirAll(d, 0o700)
}

func write(path string, b []byte) error {
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func Load(dir string) (Config, error) {
	var c Config
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if errors.Is(err, fs.ErrNotExist) {
		c.WakeServer = "https://ntfy.sh"
		return c, nil
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(b, &c)
}

func Save(dir string, c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return write(filepath.Join(dir, "config.json"), b)
}

// HostKey reads or makes the key that proves to a phone that this is the same computer.
func HostKey(dir string) (ssh.Signer, error) {
	path := filepath.Join(dir, "host_key")
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		_, k, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		p, err := ssh.MarshalPrivateKey(k, "linkwell")
		if err != nil {
			return nil, err
		}
		b = pem.EncodeToMemory(p)
		if err := write(path, b); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	return ssh.ParsePrivateKey(b)
}

// Trusted looks k up among the phones.
func (c Config) Trusted(k ssh.PublicKey) (string, bool) {
	want := string(k.Marshal())
	for _, p := range c.Phones {
		if pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(p.Key)); err == nil && string(pk.Marshal()) == want {
			return p.Name, true
		}
	}
	return "", false
}

// Lock takes the named lock of dir, or says that another linkwell has it. Call the result to give it back.
func Lock(dir, name string, wait bool) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, name+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		return nil, ErrBusy
	}
	return func() { f.Close() }, nil
}

var ErrBusy = errors.New("linkwell is already running")

// Change reads, changes and saves the config, one process at a time.
func Change(dir string, f func(*Config) error) error {
	done, err := Lock(dir, "config", true)
	if err != nil {
		return err
	}
	defer done()
	c, err := Load(dir)
	if err != nil {
		return err
	}
	if err := f(&c); err != nil {
		return err
	}
	return Save(dir, c)
}

// Changed is the time of the last change, zero without a config.
func Changed(dir string) time.Time {
	if i, err := os.Stat(filepath.Join(dir, "config.json")); err == nil {
		return i.ModTime()
	}
	return time.Time{}
}

// Topics are all wake lines with their keys.
func (c Config) Topics() map[string][]byte {
	t := map[string][]byte{}
	if c.WakeTopic != "" {
		t[c.WakeTopic] = c.WakeKey
	}
	for _, p := range c.Phones {
		if p.WakeTopic != "" {
			t[p.WakeTopic] = p.WakeKey
		}
	}
	return t
}

// AddPhone trusts p. The same key replaces its old entry; a taken name gets a number.
func (c *Config) AddPhone(p Phone) string {
	c.Phones = slices.DeleteFunc(c.Phones, func(o Phone) bool { return o.Key == p.Key })
	base := p.Name
	for n := 2; slices.ContainsFunc(c.Phones, func(o Phone) bool { return strings.EqualFold(o.Name, p.Name) }); n++ {
		p.Name = fmt.Sprintf("%s %d", base, n)
	}
	c.Phones = append(c.Phones, p)
	return p.Name
}

// DevWake makes a wake line without pairing, once.
func (c *Config) DevWake() {
	if c.WakeTopic == "" {
		c.WakeTopic, c.WakeKey = "lw-"+rand.Text()+rand.Text(), make([]byte, 32)
		rand.Read(c.WakeKey)
	}
}
