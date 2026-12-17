#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
mkdir -p dist
cd src
export CGO_ENABLED=0
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o ../dist/kitefm-windows-amd64.exe .
GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o ../dist/kitefm-linux-amd64 .
GOOS=linux   GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o ../dist/kitefm-linux-arm64 .
GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o ../dist/kitefm-darwin-arm64 .
ls -lh ../dist
