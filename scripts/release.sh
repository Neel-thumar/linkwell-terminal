#!/usr/bin/env bash
# Builds the files of a release into dist/: scripts/release.sh 0.1.0   (publishes nothing)
set -euo pipefail
cd "$(dirname "$0")/.."
v=${1:?usage: scripts/release.sh <version>}
[[ $v =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "version like 0.1.0"; exit 2; }
command -v go >/dev/null || export PATH="$HOME/.local/go/bin:$PATH" GOPATH="$HOME/.local/share/go"
export GOTOOLCHAIN=local CGO_ENABLED=0
mkdir -p dist
for arch in amd64 arm64; do
  GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=$v" -o "dist/linkwell-linux-$arch" ./cmd/linkwell
done
cp install.sh dist/
(cd dist && sha256sum linkwell-linux-amd64 linkwell-linux-arm64 install.sh >SHA256SUMS && cat SHA256SUMS)
