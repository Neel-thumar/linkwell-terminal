package wake

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOnlyFreshSignedMessagesWake(t *testing.T) {
	k, now := []byte("k"), time.Now()
	for msg, want := range map[string]bool{
		Message(k, now): true, Message([]byte("other"), now): false, Message(k, now.Add(-3*time.Minute)): false, "": false, "1.x": false,
	} {
		if Valid(k, msg, now) != want {
			t.Errorf("%q: want %v", msg, want)
		}
	}
}

func TestListen(t *testing.T) {
	k := []byte("k")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "{\"event\":\"open\"}\n{\"event\":\"message\",\"topic\":\"t\",\"message\":\"junk\"}\n{\"event\":\"message\",\"topic\":\"t\",\"message\":%q}\n", Message(k, time.Now()))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	ctx, cancel := context.WithCancel(context.Background())
	woken := make(chan struct{}, 9)
	go Listen(ctx, s.URL, map[string][]byte{"t": k, "u": []byte("x")}, func() { woken <- struct{}{} })
	select {
	case <-woken:
	case <-time.After(3 * time.Second):
		t.Fatal("not woken")
	}
	cancel()
	if len(woken) != 0 {
		t.Fatal("junk woke it")
	}
}
