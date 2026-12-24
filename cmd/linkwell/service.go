package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Neel-thumar/linkwell-terminal/internal/state"
)

const unit = `[Unit]
Description=LinkWell: a terminal of this computer for your paired phones

[Service]
ExecStart=%s run
Restart=on-failure
RestartSec=10

[Install]
WantedBy=default.target
`

func unitPath() (string, error) {
	c, err := os.UserConfigDir()
	return filepath.Join(c, "systemd", "user", "linkwell.service"), err
}

func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl --user %s: %s", strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return nil
}

// unitText quotes the path the way systemd reads it.
func unitText(exe string) string {
	return fmt.Sprintf(unit, `"`+strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$").Replace(exe)+`"`)
}

func installService() error {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("this system has no systemd; start \"linkwell run\" at login yourself")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	path, err := unitPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(unitText(exe)), 0o644); err != nil {
		return err
	}
	for _, a := range [][]string{{"daemon-reload"}, {"enable", "linkwell.service"}, {"restart", "linkwell.service"}} {
		if err := systemctl(a...); err != nil {
			return err
		}
	}
	fmt.Println("linkwell runs now, and starts when you log in.")
	return nil
}

func uninstall(dir string) error {
	path, err := unitPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		if err := systemctl("disable", "--now", "linkwell.service"); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		_ = systemctl("daemon-reload")
		fmt.Println("Service stopped and removed.")
	}
	if done, err := state.Lock(dir, "run", false); err != nil {
		return errors.New("linkwell still runs somewhere (linkwell run); stop it first")
	} else {
		done()
	}
	if ask("Forget the paired phones and this computer's key too (" + dir + ")?") {
		// Only our own files: LINKWELL_HOME may point anywhere.
		for _, f := range []string{"config.json", "config.json.new", "host_key", "host_key.new", "now", "run.lock", "config.lock"} {
			_ = os.Remove(filepath.Join(dir, f))
		}
		_ = os.Remove(dir)
		fmt.Println("Forgotten. Remove this computer in the LinkWell app as well.")
	} else {
		fmt.Println("Kept", dir)
	}
	if exe, err := os.Executable(); err == nil {
		fmt.Println("Last step, the program itself: rm", exe)
	}
	return nil
}
