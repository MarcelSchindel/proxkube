#!/bin/sh
# proxkube installer: curl -fsSL https://proxkube.dev/install.sh | sh
# Downloads the latest proxkube binary for Linux (amd64) from GitHub Releases.
# Installs to /usr/local/bin (with sudo if needed) or $PROXKUBE_INSTALL_DIR.
set -eu

url="https://github.com/MarcelSchindel/proxkube/releases/download/latest/proxkube-linux-amd64"

case "$(uname -s)/$(uname -m)" in
  Linux/x86_64|Linux/amd64) ;;
  *) echo "proxkube: only Linux amd64 is supported (on Windows use proxkube Desktop: https://proxkube.dev)" >&2; exit 1 ;;
esac

dir="${PROXKUBE_INSTALL_DIR:-/usr/local/bin}"
tmp="$(mktemp)"
trap 'rm -f "$tmp"' EXIT

echo "Downloading proxkube …"
if command -v curl >/dev/null 2>&1; then
  curl -fsSL "$url" -o "$tmp"
else
  wget -qO "$tmp" "$url"
fi
chmod 0755 "$tmp"

if [ -w "$dir" ]; then
  mv "$tmp" "$dir/proxkube"
elif command -v sudo >/dev/null 2>&1; then
  sudo install -m 0755 "$tmp" "$dir/proxkube"
else
  echo "proxkube: no write access to $dir – set PROXKUBE_INSTALL_DIR to a directory in your PATH" >&2
  exit 1
fi

echo "Installed: $dir/proxkube"
"$dir/proxkube" version 2>/dev/null || true
echo
echo "Next:"
echo "  proxkube init    # create ~/.config/proxkube/proxkube.env from the commented example"
echo "  proxkube         # TUI – Settings › Config Editor to fill it in, then Cluster Management › Install"
