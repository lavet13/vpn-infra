#!/usr/bin/env bash
# builds warp-test for Linux, Windows and Android

set -eu
cd "$(dirname "$0")"

build() {
  GOOS=$1 GOARCH=$2 go build -trimpath -ldflags='-s -w' -o "$3" .
}

build linux   amd64 warp-test
build windows amd64 warp-test.exe
build android arm64 warp-test-android
