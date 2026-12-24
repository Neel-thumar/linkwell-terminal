package shell

import (
	"os"
	"slices"
	"strconv"
	"strings"
)

// userShell also works in a service, where $SHELL may be missing.
func userShell() string {
	if sh := os.Getenv("SHELL"); sh != "" {
		return sh
	}
	b, _ := os.ReadFile("/etc/passwd")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Split(l, ":"); len(f) == 7 && f[2] == strconv.Itoa(os.Getuid()) {
			return f[6]
		}
	}
	return ""
}

// environ is ours without what belongs to the service itself.
func environ() []string {
	return slices.DeleteFunc(os.Environ(), func(v string) bool {
		n, _, _ := strings.Cut(v, "=")
		return slices.Contains([]string{"INVOCATION_ID", "JOURNAL_STREAM", "SYSTEMD_EXEC_PID", "NOTIFY_SOCKET", "MEMORY_PRESSURE_WATCH", "MEMORY_PRESSURE_WRITE", "MANAGERPID", "MANAGERPIDFDID", "LINKWELL_HOME", "LINKWELL_QUIET"}, n)
	})
}
