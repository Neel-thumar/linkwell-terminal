// linkwell gives a paired phone a terminal on this computer.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/Neel-thumar/linkwell-terminal/internal/pair"
	"github.com/Neel-thumar/linkwell-terminal/internal/state"
)

const defaultHub = "https://communication-hub.onrender.com"

var version = "dev" // set by scripts/release.sh

const help = `linkwell: a terminal of this computer on your phone

  linkwell pair              connect a phone (shows a QR code for the LinkWell app)
      --name NAME            how the phone shows this computer
      --hub URL              another hub than ` + defaultHub + `
      --new                  forget all phones and start over
  linkwell status            is it running, who may connect
  linkwell phones            the phones that may connect
  linkwell remove-phone NAME take a phone's access away, at once
  linkwell pause | resume    nothing can connect until resume
  linkwell install-service   start by itself when you log in
  linkwell uninstall         stop, and remove the service (asks about the rest)
  linkwell run               run here in the foreground
  linkwell fingerprint       this computer's key
  linkwell version
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "linkwell:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cmd := "help"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "help", "-h", "--help":
		fmt.Print(help)
		return nil
	case "version", "--version":
		fmt.Println("linkwell", version)
		return nil
	}
	if os.Geteuid() == 0 {
		return errors.New("do not run this as root: phones get a terminal as the user who runs it")
	}
	dir, err := state.Dir()
	if err != nil {
		return err
	}
	conf, err := state.Load(dir)
	if err != nil {
		return err
	}
	host, err := state.HostKey(dir)
	if err != nil {
		return err
	}
	switch cmd {
	case "run":
		return serve(dir, host)
	case "pair", "add-phone":
		return pairPhone(dir, conf, host, args)
	case "status":
		return status(dir, conf)
	case "phones":
		if len(conf.Phones) == 0 {
			fmt.Println("No phone may connect. Add one with: linkwell pair")
		}
		for _, p := range conf.Phones {
			fmt.Println(p.Name)
		}
		return nil
	case "remove-phone":
		name := strings.Join(args, " ")
		err := state.Change(dir, func(c *state.Config) error {
			n := len(c.Phones)
			c.Phones = slices.DeleteFunc(c.Phones, func(p state.Phone) bool { return strings.EqualFold(p.Name, name) })
			if len(c.Phones) == n {
				return fmt.Errorf("no phone called %q; see: linkwell phones", name)
			}
			return nil
		})
		if err == nil {
			fmt.Println("Removed. It can no longer connect.")
		}
		return err
	case "pause", "resume":
		if err := state.Change(dir, func(c *state.Config) error { c.Paused = cmd == "pause"; return nil }); err != nil {
			return err
		}
		fmt.Println(map[string]string{"pause": "Paused. No phone can connect until: linkwell resume", "resume": "Phones can connect again."}[cmd])
		return nil
	case "install-service":
		return installService()
	case "uninstall":
		return uninstall(dir)
	case "fingerprint":
		fmt.Println(ssh.FingerprintSHA256(host.PublicKey()))
		return nil
	case "dev-setup": // local tests without pairing
		if len(args) != 3 {
			return errors.New("usage: linkwell dev-setup <hub url> <token> <phone public key>")
		}
		if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(args[2])); err != nil {
			return err
		}
		return state.Change(dir, func(c *state.Config) error {
			c.Hub, c.Token, c.Phones = args[0], args[1], []state.Phone{{Name: "test phone", Key: args[2]}}
			c.DevWake()
			return nil
		})
	}
	return fmt.Errorf("unknown command %q; see: linkwell help", cmd)
}

func pairPhone(dir string, conf state.Config, host ssh.Signer, args []string) error {
	fs := flag.NewFlagSet("pair", flag.ContinueOnError)
	name, _ := os.Hostname()
	hub := conf.Hub
	if hub == "" {
		hub = defaultHub
	}
	fs.StringVar(&hub, "hub", hub, "hub address")
	fs.StringVar(&name, "name", name, "name of this computer")
	fresh := fs.Bool("new", false, "forget all phones and start over")
	if err := fs.Parse(args); err != nil {
		return err
	}
	hub, err := pair.CheckHub(hub)
	if err != nil {
		return err
	}
	if conf.Hub != "" && conf.Hub != hub && len(conf.Phones) > 0 && !*fresh {
		return errors.New("this computer uses another hub; add --new to forget its phones and start over")
	}
	device := conf.DeviceID
	if *fresh || conf.Hub != hub {
		device = ""
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Println("Asking the hub (it can take a minute to wake up) ...")
	if device != "" { // removed in the app since? Then this place is dead, for the other phones too
		switch err := renew(ctx, dir, conf); {
		case errors.Is(err, pair.ErrGone):
			device, *fresh = "", true
		case err != nil:
			return err
		}
	}
	l, err := pair.Start(ctx, hub, pair.CleanName(name, "My computer"), device, host.PublicKey())
	if err != nil {
		return err
	}
	code, err := pair.QR(l.URL)
	if err != nil {
		return err
	}
	fmt.Printf("\n%s\nScan this in the LinkWell app: New chat > Connect something else > Terminal.\nWhoever scans it can use this computer as you. It works once, for %d minutes.\nWaiting ...\n", code, int(time.Until(l.Expires).Round(time.Minute).Minutes()))
	r, err := l.Wait(ctx)
	if err != nil {
		return err
	}
	var added string
	err = state.Change(dir, func(c *state.Config) error {
		if *fresh || c.Hub != hub {
			c.Phones, c.Token, c.DeviceID, c.WakeTopic, c.WakeKey = nil, "", "", "", nil
		}
		if r.Token != "" {
			c.Token, c.DeviceID, c.TokenSince = r.Token, r.DeviceID, time.Now()
		}
		if c.Token == "" {
			return errors.New("the phone sent no place at the hub; update the LinkWell app and try again")
		}
		c.Hub, c.Paused = hub, false
		added = c.AddPhone(r.Phone)
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Printf("Connected: %s\n", added)
	if done, err := state.Lock(dir, "run", false); err == nil {
		done()
		fmt.Println("linkwell is not running yet. Start it for good with: linkwell install-service")
	}
	return nil
}

// renew swaps the hub token, unless the config has moved on meanwhile.
func renew(ctx context.Context, dir string, conf state.Config) error {
	t, err := pair.Refresh(ctx, conf.Hub, conf.Token)
	if err != nil {
		return err
	}
	return state.Change(dir, func(c *state.Config) error {
		if c.Token == conf.Token {
			c.Token, c.TokenSince = t, time.Now()
		}
		return nil
	})
}

func status(dir string, conf state.Config) error {
	running := "not running (linkwell install-service, or linkwell run)"
	if done, err := state.Lock(dir, "run", false); err == nil {
		done()
	} else {
		running = "running"
		if b, err := os.ReadFile(dir + "/now"); err == nil {
			running += ", " + strings.TrimSpace(string(b))
		}
	}
	if conf.Paused {
		running += "; PAUSED, nobody can connect"
	}
	fmt.Println("linkwell:", running)
	if conf.Hub != "" {
		fmt.Println("hub:     ", conf.Hub)
	}
	fmt.Println("phones:  ", len(conf.Phones))
	for _, p := range conf.Phones {
		fmt.Println("  -", p.Name)
	}
	return nil
}

// ask reads the answer from the terminal itself, so it works in "curl | sh" too. No terminal means no.
func ask(question string) bool {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer tty.Close()
	io.WriteString(tty, question+" [y/N] ")
	a, _ := bufio.NewReader(tty).ReadString('\n')
	a = strings.ToLower(strings.TrimSpace(a))
	return a == "y" || a == "yes"
}

func notify(phone string) {
	if path, err := exec.LookPath("notify-send"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = exec.CommandContext(ctx, path, "--app-name=LinkWell", "--icon=utilities-terminal", "Terminal opened from your phone", strings.NewReplacer("<", "", ">", "", "&", "").Replace(phone)+" is connected to this computer.").Run()
	}
}
