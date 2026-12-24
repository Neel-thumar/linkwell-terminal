// Package wake lets a phone wake this computer's hub connection through a message service (ntfy).
// The message holds a time and a signature, nothing else, and opens nothing by itself.
package wake

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const fresh = 2 * time.Minute

func sign(key []byte, ts string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("linkwell-wake-1:" + ts))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// Message is what the phone publishes.
func Message(key []byte, now time.Time) string {
	ts := strconv.FormatInt(now.UnixMilli(), 10)
	return ts + "." + sign(key, ts)
}

// Valid reports whether msg was made with key within the last two minutes.
func Valid(key []byte, msg string, now time.Time) bool {
	ts, sig, ok := strings.Cut(msg, ".")
	ms, err := strconv.ParseInt(ts, 10, 64)
	if !ok || err != nil || now.Sub(time.UnixMilli(ms)).Abs() > fresh {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(sign(key, ts)))
}

// Listen reports every valid wake message on the topics (each with its key) until ctx ends. It reconnects by itself.
func Listen(ctx context.Context, server string, topics map[string][]byte, woken func()) {
	if len(topics) == 0 {
		return
	}
	wait := time.Second
	for ctx.Err() == nil {
		began := time.Now()
		_ = listen(ctx, server, topics, woken)
		if time.Since(began) > time.Minute {
			wait = time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		wait = min(wait*2, 5*time.Minute)
	}
}

func listen(ctx context.Context, server string, topics map[string][]byte, woken func()) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// since: a wake sent while this line was down still counts; Valid drops old ones.
	req, err := http.NewRequestWithContext(ctx, "GET", server+"/"+strings.Join(slices.Sorted(maps.Keys(topics)), ",")+"/json?since=2m", nil)
	if err != nil {
		return err
	}
	// The service says "keepalive" about every 45 s; silence means a dead line (a laptop that slept).
	silent := time.AfterFunc(2*time.Minute, cancel)
	defer silent.Stop()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("wake service: %s", res.Status)
	}
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		silent.Reset(2 * time.Minute)
		var m struct{ Event, Topic, Message string }
		if json.Unmarshal(sc.Bytes(), &m) == nil && m.Event == "message" && topics[m.Topic] != nil && Valid(topics[m.Topic], m.Message, time.Now()) {
			woken()
		}
	}
	return sc.Err()
}
