# linkwell-terminal
> Context note. Follows the Context Notes Protocol: read `AGENTS.md` in the project root before editing this file or the code it describes.

Verified: 2026-12-25

## Project
The laptop side of LinkWell's terminal: a paired phone gets a real shell of this computer. The plan and its reasons are in the repo of the LinkWell app: `_context/terminal.md` (branch `terminal`). Linux only for now.

## Stack and commands
- Go 1.27 in `~/.local/go` (not on PATH): `export PATH=$HOME/.local/go/bin:$PATH GOPATH=$HOME/.local/share/go GOTOOLCHAIN=local`
- `go test -race ./...` (real shells, no network), `go build -o bin/ ./cmd/...`
- The app's `core` tests run these programs: `LINKWELL_TERMINAL_BIN=<this>/bin ./gradlew :core:test --tests '*terminal*'`

## Files
- [PROTOCOL.md](./PROTOCOL.md): what phone, hub and computer say to each other; the contract with the app and the hub.
- [cmd/linkwell](./cmd/linkwell/main.go): the commands. `dev-setup` is for local tests without pairing and is not in the help. Refuses to run as root. State in `~/.config/linkwell` or `LINKWELL_HOME`.
  - [serve.go](./cmd/linkwell/serve.go): `run`. Sleeps on the wake lines, joins the hub when woken, leaves after 10 quiet minutes (`LINKWELL_QUIET` for tests). Looks at the config's time stamp every 2 s: `pair`, `remove-phone` and `pause` only write the file, and `run` follows, cutting phones that lost access. Writes its state for `status` to the file `now`.
  - [service.go](./cmd/linkwell/service.go): systemd user unit, uninstall.
- [internal/pair](./internal/pair/pair.go): pairing on the computer's side; [qr.go](./internal/pair/qr.go) draws the code with its own colours, so any theme works.
- [install.sh](./install.sh): for `curl | sh`. `LINKWELL_FROM`, `LINKWELL_BIN_DIR`, `LINKWELL_ONLY_FILES=1` let it be tried without touching the system. [scripts/release.sh](./scripts/release.sh) `<version>`: release files into `dist/`, publishes nothing. [README.md](./README.md): for users.
- [cmd/devrelay](./cmd/devrelay/main.go): stand-in for the hub's relay, local tests only.
- [internal/shell](./internal/shell/session.go): shells in pseudo-terminals that outlive the phone's connection; one watcher at a time, the newest wins. [ring.go](./internal/shell/ring.go): the last 1 MB for a returning phone.
- [internal/sshd](./internal/sshd/sshd.go): SSH server on given connections. Only "session" channels with a shell: no forwarding; exec knows only `terminals`, `kill <id>`, `rename <id> <name>` ([manage.go](./internal/shell/manage.go)), each answers with the list. The env request `LINKWELL_SESSION` names the shell.
- [internal/relay](./internal/relay/relay.go): the hub line and one line per phone. [dev.go](./internal/relay/dev.go): the relay itself, a model for the hub's endpoints, pairing links and a `/pair` that takes any code.
- [internal/wake](./internal/wake/wake.go): signed wake messages over ntfy, all phones' topics in one connection. Same text as `Wake.kt` in the app.
- [internal/state](./internal/state/state.go): host key, hub token and device id, trusted phones with their wake lines (files 0600). Change the config only through `Change` (locked).

## Decisions
- 2026-12-25 `run` renews the hub token every 7 days and `pair` renews it first: a 401 there means the computer was removed in the app, so pairing starts over, otherwise the QR would name a dead device.
- 2026-12-25 `run` follows the config file instead of a socket, because every command then works the same whether it runs or not.
- 2026-12-25 The phone sends the new hub device's id in the sealed answer (`device`), because `POST /pair` does not return it and a `terminal:host` token may not read `/devices/me`.

## Lessons
- 2026-12-25 `pty.Setsize` uses the bare descriptor: never after or during Close (the race test caught it, only on a busy computer). `Session.closed` guards it.
- 2026-12-25 Replayed output must not contain terminal questions (cursor place, colours): the phone answers them again and the answer is typed into the shell. `questions` in ring.go drops them.
- 2026-12-25 A background job keeps a finished shell's terminal open, so the end of the shell counts, not the end of the output.
- 2026-12-25 Go's SSH has no compression and encrypted bytes do not compress: saving data must happen elsewhere (direct path, limits).
- 2026-12-25 Wake over ntfy.sh: 0.65 s from publish to being on the hub line; asleep it uses 15 MB.

## Now
Pairing, commands, installer and release script are written and tested against the dev relay. Next: the hub's endpoints (PROTOCOL.md), the app's pairing, a GitHub repo with a first release; `install-service` was never run for real. No licence yet: the owner's choice.
