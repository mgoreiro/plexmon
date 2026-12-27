#!/bin/sh
# Compila binarios estáticos para macOS (Intel y ARM) y Linux (amd64 y arm64).
set -e
mkdir -p dist
for t in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64; do
  os=${t%/*}; arch=${t#*/}
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "dist/plexmon-$os-$arch" .
  echo "OK dist/plexmon-$os-$arch"
done
