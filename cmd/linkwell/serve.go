package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/Neel-thumar/linkwell-terminal/internal/pair"
	"github.com/Neel-thumar/linkwell-terminal/internal/relay"
	"github.com/Neel-thumar/linkwell-terminal/internal/shell"
	"github.com/Neel-thumar/linkwell-terminal/internal/sshd"
	"github.com/Neel-thumar/linkwell-terminal/internal/state"
	"github.com/Neel-thumar/linkwell-terminal/internal/wake"
)

// quiet is how long the hub line stays open with no phone on it.
var quiet = 10 * time.Minute

// look is how often the config's time stamp is checked; reading a time stamp costs nothing.
const look = 2 * time.Second

// renewAfter is far below the token's 90 days, so a computer may be off for long.
const renewAfter = 7 * 24 * time.Hour

// keepToken renews the token when it is time. Looks at the clock on the wall: a laptop that sleeps stops timers.
func keepToken(ctx context.Context, dir string, c state.Config, log *slog.Logger, now func(string)) {
	for {
		if time.Since(c.TokenSince) > renewAfter {
			err := renew(ctx, dir, c)
			if err == nil || ctx.Err() != nil {
				return // the new token changes the config, and serve starts this again with it
			}
			log.Warn("token not renewed", "err", err)
			if errors.Is(err, pair.ErrGone) {
				now(err.Error())
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

func serve(dir string, host ssh.Signer) error {
	done, err := state.Lock(dir, "run", false)
	if err != nil {
		return err
	}
	defer done()
	if v := os.Getenv("LINKWELL_QUIET"); v != "" { // tests
		if d, err := time.ParseDuration(v); err == nil {
			quiet = d
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	now := func(s string) {
		log.Info(s)
		_ = os.WriteFile(filepath.Join(dir, "now"), []byte(s+"\n"), 0o600)
	}
	defer os.Remove(filepath.Join(dir, "now"))

	var conf atomic.Pointer[state.Config]
	stamp := state.Changed(dir)
	c, err := state.Load(dir)
	if err != nil {
		return err
	}
	conf.Store(&c)

	shells := &shell.Manager{}
	defer shells.CloseAll()
	server := sshd.New(host, shells, log, func(k ssh.PublicKey) (string, bool) {
		c := conf.Load()
		if c.Paused {
			return "", false
		}
		return c.Trusted(k)
	})
	server.Connected = func(phone string) { go notify(phone) }

	woken := make(chan struct{}, 1)
	var phones atomic.Int64 // connected now
	wakeUp := func() {
		select {
		case woken <- struct{}{}:
		default:
		}
	}
	serveOne := func(c net.Conn) {
		phones.Add(1)
		defer func() { phones.Add(-1); wakeUp() }() // the quiet time begins now
		if err := server.Serve(c); err != nil {
			log.Warn("connection refused", "err", err)
		}
	}

	for { // once per configuration
		c := *conf.Load()
		part, cancel := context.WithCancel(ctx)
		finished := make(chan struct{})
		if c.Paused || c.Hub == "" || c.Token == "" {
			if c.Paused {
				now("paused")
			} else {
				now("waiting for the first phone (linkwell pair)")
			}
			close(finished)
		} else {
			go wake.Listen(part, c.WakeServer, c.Topics(), wakeUp)
			wakeUp() // right after the start, or after pairing, a phone is often waiting
			go func() {
				defer close(finished)
				// Paired computers only: dev-setup has no place at a hub.
				if c.DeviceID != "" {
					go keepToken(part, dir, c, log, now)
				}
				h := &relay.Host{Hub: c.Hub, Token: c.Token, Serve: serveOne}
				for {
					now("sleeping")
					select {
					case <-part.Done():
						return
					case <-woken:
					}
					awake(part, h, &phones, woken, log, now)
				}
			}()
		}
		var next *state.Config
		for next == nil && ctx.Err() == nil {
			select {
			case <-ctx.Done():
			case <-time.After(look):
				t := state.Changed(dir)
				if t.Equal(stamp) {
					continue
				}
				n, err := state.Load(dir)
				if err != nil {
					continue
				}
				stamp = t
				if !reflect.DeepEqual(n, *conf.Load()) {
					next = &n
				}
			}
		}
		if next != nil {
			conf.Store(next)
			server.Recheck()
		}
		cancel()
		<-finished
		if ctx.Err() != nil {
			return nil
		}
	}
}

// awake holds the hub line, over broken connections too, until nobody has used it for a while.
func awake(ctx context.Context, h *relay.Host, phones *atomic.Int64, woken <-chan struct{}, log *slog.Logger, now func(string)) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for wait := time.Second; ctx.Err() == nil; wait = min(wait*2, time.Minute) {
			err := h.Wait(ctx, func() { now("connected to the hub"); wait = time.Second })
			if ctx.Err() == nil {
				log.Warn("hub line ended", "err", err)
			}
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
		}
	}()
	idle := time.NewTimer(quiet)
	defer idle.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-woken:
			idle.Reset(quiet)
		case <-idle.C:
			if phones.Load() == 0 {
				return
			}
			idle.Reset(quiet)
		}
	}
}
