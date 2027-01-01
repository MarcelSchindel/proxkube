#!/bin/sh
# Makes the pictures for the terminal on the website (landing/terminal-*.json)
# from the real interface and the demo cluster of the tests. It works in
# /home/you, so that the paths in the pictures look like yours.
set -eu
cd "$(dirname "$0")/.."
[ ! -e /home/you ] || { echo "/home/you already exists"; exit 1; }
mkdir -p /home/you/bin
trap 'rm -rf /home/you' EXIT
go test -c -o /home/you/bin/proxkube ./cmd/proxkube
out=$(cd "${1:-landing}" && pwd)
cd cmd/proxkube
TERMINAL_DEMO="$out" /home/you/bin/proxkube -test.v -test.run TestTerminalDemo
