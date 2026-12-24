#!/usr/bin/env bash
set -euo pipefail

REPO="MarcelSchindel/proxkube"
INSTALL_DIR="${PROXKUBE_INSTALL_DIR:-/usr/local/bin}"
BINARY="proxkube"

# ── helpers ───────────────────────────────────────────────────────────────────

red()   { printf '\033[0;31m%s\033[0m\n' "$*"; }
green() { printf '\033[0;32m%s\033[0m\n' "$*"; }
yellow(){ printf '\033[0;33m%s\033[0m\n' "$*"; }
bold()  { printf '\033[1m%s\033[0m\n' "$*"; }
info()  { printf '  %s\n' "$*"; }

# ── git pull ──────────────────────────────────────────────────────────────────

git_pull() {
  local dir
  dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  if git -C "$dir" rev-parse --git-dir &>/dev/null; then
    bold "==> Updating repo"
    git -C "$dir" pull --ff-only
    echo
  fi
}

# ── watch latest actions run ──────────────────────────────────────────────────

watch_latest_run() {
  local run_id
  run_id=$(gh run list --repo "$REPO" --limit 1 --json databaseId --jq '.[0].databaseId')

  if [[ -z "$run_id" ]]; then
    yellow "No Actions run found — skipping watch."
    echo
    return
  fi

  local status
  status=$(gh run view "$run_id" --repo "$REPO" --json status --jq '.status')

  if [[ "$status" == "completed" ]]; then
    local conclusion
    conclusion=$(gh run view "$run_id" --repo "$REPO" --json conclusion --jq '.conclusion')
    bold "==> Latest Actions run #${run_id} already completed: ${conclusion}"
    echo
    return
  fi

  bold "==> Watching GitHub Actions run #${run_id}"
  info "https://github.com/${REPO}/actions/runs/${run_id}"
  echo

  gh run watch "$run_id" --repo "$REPO" --exit-status
  echo
  green "Build succeeded!"
  echo
}

# ── download binary ───────────────────────────────────────────────────────────

download_binary() {
  local tag="${1:-}"

  bold "==> Fetching latest release"
  local version
  if [[ -n "$tag" ]]; then
    version="$tag"
  else
    version="latest"
  fi

  info "Version : ${version}"
  info "Target  : ${INSTALL_DIR}/${BINARY}"
  echo

  local tmp
  tmp=$(mktemp -d)

  bold "==> Downloading proxkube-linux-amd64"
  gh release download "$version" \
    --repo "$REPO" \
    --pattern "proxkube-linux-amd64" \
    --dir "$tmp"

  chmod +x "${tmp}/proxkube-linux-amd64"

  if [[ ! -w "$INSTALL_DIR" ]]; then
    sudo mv "${tmp}/proxkube-linux-amd64" "${INSTALL_DIR}/${BINARY}"
  else
    mv "${tmp}/proxkube-linux-amd64" "${INSTALL_DIR}/${BINARY}"
  fi
  rm -rf "$tmp"

  green "Installed: $(${INSTALL_DIR}/${BINARY} version)"
}

# ── main ──────────────────────────────────────────────────────────────────────

usage() {
  cat <<EOF
Usage: $0 [OPTIONS]

Options:
  --watch-only     Only watch the latest Actions run, don't download
  --download-only  Skip watching, download current latest release
  --tag TAG        Download a specific release tag (e.g. v2.1.0)
  -h, --help       Show this help

By default: git pull → watch active run → download latest binary.
EOF
}

main() {
  local watch_only=false download_only=false tag=""

  while [[ $# -gt 0 ]]; do
    case "$1" in
      --watch-only)    watch_only=true ;;
      --download-only) download_only=true ;;
      --tag)           tag="$2"; shift ;;
      -h|--help)       usage; exit 0 ;;
      *) red "Unknown option: $1"; usage; exit 1 ;;
    esac
    shift
  done

  bold "proxkube updater"
  echo

  if ! $download_only; then
    git_pull
  fi

  if ! $download_only; then
    watch_latest_run
  fi

  if ! $watch_only; then
    download_binary "$tag"
  fi
}

main "$@"
