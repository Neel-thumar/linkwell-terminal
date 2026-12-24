package shell

import (
	"bytes"
	"regexp"
)

// ring keeps the newest KeepBytes of output.
type ring struct {
	b   []byte
	cut bool // older output was dropped
}

func (r *ring) add(p []byte) {
	r.b = append(r.b, p...)
	if len(r.b) > 2*KeepBytes { // rarely, so output stays cheap
		r.b = append([]byte(nil), r.b[len(r.b)-KeepBytes:]...)
		r.cut = true
	}
}

// Questions a program asked the terminal (cursor place, colours, kind of terminal). Shown again, the phone would
// answer them a second time, and the answers would land in the shell as typed text.
var questions = regexp.MustCompile(`\x1b\[[?>=]?[0-9;]*(?:n|c|\$p|q)|\x1b\[(?:1[1-9]|2[01])(?:;[0-9]+)*t|\x1b\[\?u|\x1b\](?:4;[0-9]+|5[0-9]?|1[0-9]|52;[a-z]*);\?(?:\x07|\x1b\\)|\x1bP[+$]q[^\x1b]*\x1b\\|\x1bZ|\x05`)

func (r *ring) replay() []byte {
	b := r.b
	if len(b) > KeepBytes {
		b = b[len(b)-KeepBytes:]
	}
	if r.cut || len(b) < len(r.b) {
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:] // do not begin inside a control sequence
		}
	}
	return questions.ReplaceAllFunc(b, func(m []byte) []byte {
		if bytes.HasSuffix(m, []byte(" q")) {
			return m
		}
		return nil
	})
}
