#!/usr/bin/env bash
# Build static binaries into dist/. Needs Go 1.24+. No cgo.
#   llm-provision (server): Linux only.   llm-client (OpenCode setup): Linux and macOS.
# VERSION=v1.0.0 ./build.sh sets the version the programs print (default: git describe, else "dev").
set -euo pipefail
cd "$(dirname "$0")"
mkdir -p dist
VERSION=${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
b() { CGO_ENABLED=0 GOOS=$1 GOARCH=$2 go build -trimpath -ldflags "-s -w -X llm-provisioner/internal/sys.Version=${VERSION#v}" -o "dist/$3-$1-$2" "./cmd/$3"; echo "built dist/$3-$1-$2"; }
for t in linux/amd64 linux/arm64; do b "${t%/*}" "${t#*/}" llm-provision; done
for t in linux/amd64 linux/arm64 darwin/arm64 darwin/amd64; do b "${t%/*}" "${t#*/}" llm-client; done
