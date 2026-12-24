#!/bin/sh
# Installs linkwell for this user, without root:
#   curl -fsSL https://github.com/Neel-thumar/linkwell-terminal/releases/latest/download/install.sh | sh
set -eu

main() {
  from=${LINKWELL_FROM:-https://github.com/Neel-thumar/linkwell-terminal/releases/latest/download}
  to=${LINKWELL_BIN_DIR:-$HOME/.local/bin}
  die() { echo "linkwell: $*" >&2; exit 1; }

  [ "$(id -u)" != 0 ] || die "run this as your normal user, not as root"
  [ "$(uname -s)" = Linux ] || die "only Linux works for now"
  case $(uname -m) in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) die "no program for $(uname -m) yet" ;;
  esac
  file=linkwell-linux-$arch
  command -v curl >/dev/null || die "curl is missing"
  command -v sha256sum >/dev/null || die "sha256sum is missing"

  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT INT TERM
  echo "Downloading $file ..."
  curl -fsSL --retry 2 -o "$tmp/$file" "$from/$file" || die "download failed"
  curl -fsSL --retry 2 -o "$tmp/SHA256SUMS" "$from/SHA256SUMS" || die "download failed"
  want=$(awk -v f="$file" '$2 == f { print $1 }' "$tmp/SHA256SUMS")
  have=$(sha256sum "$tmp/$file" | cut -d' ' -f1)
  [ -n "$want" ] && [ "$want" = "$have" ] || die "the download is damaged or was changed; nothing was installed"

  mkdir -p "$to"
  chmod 755 "$tmp/$file"
  cp "$tmp/$file" "$to/.linkwell.new"
  mv -f "$to/.linkwell.new" "$to/linkwell"
  echo "Installed $to/linkwell ($("$to/linkwell" version))"
  case ":$PATH:" in *":$to:"*) ;; *) echo "Note: $to is not in your PATH yet; log in again, or call it as $to/linkwell" ;; esac

  [ -z "${LINKWELL_ONLY_FILES:-}" ] || return 0
  "$to/linkwell" install-service || echo "It will not start by itself. Start it with: $to/linkwell run"
  if [ -r /dev/tty ] && (: </dev/tty) 2>/dev/null; then
    "$to/linkwell" pair </dev/tty || echo "Connect a phone later with: linkwell pair"
  else
    echo "Now connect your phone: linkwell pair"
  fi
}

# Called at the end, so half a download runs nothing.
main
