package shell

import (
	"strings"
	"testing"
)

func TestReplayAsksNothing(t *testing.T) {
	r := ring{}
	r.add([]byte("a\x1b[6nb\x1b[cc\x1b[>cd\x1b]11;?\x07e\x1b[?2026$pf\x1b[31mred\x1b[2 q\x1b]0;title\x07\x1bP+q544e\x1b\\g\x1b[?1049h"))
	if got, want := string(r.replay()), "abcdef\x1b[31mred\x1b[2 q\x1b]0;title\x07g\x1b[?1049h"; got != want {
		t.Fatalf("%q", got)
	}
}

func TestReplayStartsAtALine(t *testing.T) {
	r := ring{}
	for range 3 * KeepBytes / 10 {
		r.add([]byte("123456789\n"))
	}
	if got := r.replay(); len(got) > KeepBytes || !strings.HasPrefix(string(got), "123456789\n") {
		t.Fatal(len(got))
	}
}
