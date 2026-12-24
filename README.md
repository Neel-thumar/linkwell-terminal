# LinkWell terminal

A real terminal of your Linux computer in the LinkWell app on your phone: your own shell, colours, vim, Ctrl+C, several terminals at once. They keep running when you close the app.

## Install

```sh
curl -fsSL https://github.com/Neel-thumar/linkwell-terminal/releases/latest/download/install.sh | sh
```

No root needed. It puts one program in `~/.local/bin`, starts it with your login and shows a QR code. Scan it in the LinkWell app: **New chat > Connect something else > Terminal**. Linux on x86-64 and ARM64; other systems later.

## Good to know

- Whoever has a paired phone and can unlock it can do on this computer whatever you can. Pair only your own phones.
- The computer must be on and awake.
- The phone opens new terminals. It cannot take over a window that is already open.

```
linkwell status              is it running, who may connect
linkwell pair                connect another phone
linkwell phones              list them
linkwell remove-phone NAME   take access away, at once
linkwell pause / resume      nobody can connect until resume
```

## How it is protected

- Everything between phone and computer is SSH. The hub passes it on and cannot read it.
- The QR code carries the computer's key and a one-time secret straight to your phone. The hub never gets them, so an account alone does not open your computer.
- The phone's key is made in its secure hardware and cannot be copied out.
- The program opens no port and runs as you, never as root. `sudo` asks for its password as always.
- While nobody uses it, it only waits for a signed wake-up message at ntfy.sh. That service sees that something was woken, and network addresses, never content. A wake-up opens nothing by itself.
- A desktop notification tells you when a phone connects. What you type and see is never logged.

## Remove it

```sh
linkwell uninstall
rm ~/.local/bin/linkwell
```

Then remove the computer in the app too.

## Build it yourself

Go 1.27: `go test ./...`, `go build ./cmd/linkwell`. How phone, hub and computer talk: [PROTOCOL.md](./PROTOCOL.md).
