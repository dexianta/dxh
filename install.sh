#!/bin/sh
set -eu

# dxh installer — https://github.com/dexianta/dxh
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/dexianta/dxh/main/install.sh | sh -s -- --version v0.1.13 --dir ~/.local/bin

REPO="dexianta/dxh"
INSTALL_DIR="${DXH_INSTALL_DIR:-${HOME}/.local/bin}"
VERSION="${DXH_VERSION:-}"

usage() {
  cat <<'EOF'
Install dxh (Dexian Harness) from GitHub Releases.

Options:
  -v, --version <tag>   Install a specific release tag (e.g. v0.1.13)
  -d, --dir <path>      Install directory (default: ~/.local/bin)
  -h, --help            Show this help message

Environment variables:
  DXH_VERSION           Release tag to install (defaults to latest)
  DXH_INSTALL_DIR       Install directory (defaults to ~/.local/bin)
EOF
}

say() {
  printf '%s\n' "$*"
}

err() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

need_cmd() {
  command -v "$1" >/dev/null 2>&1 || err "required command not found: $1"
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    -v|--version)
      [ "$#" -ge 2 ] || err "missing value for $1"
      VERSION="$2"
      shift 2
      ;;
    -d|--dir)
      [ "$#" -ge 2 ] || err "missing value for $1"
      INSTALL_DIR="$2"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      err "unknown argument: $1 (run with --help for usage)"
      ;;
  esac
done

need_cmd curl
need_cmd tar
need_cmd uname
need_cmd mktemp

detect_os() {
  case "$(uname -s)" in
    Darwin) printf 'darwin' ;;
    Linux)  printf 'linux' ;;
    *)      err "unsupported operating system: $(uname -s) (supported: macOS, Linux)" ;;
  esac
}

detect_arch() {
  _os="$1"
  _arch="$(uname -m)"
  if [ "$_os" = "darwin" ] && [ "$_arch" = "x86_64" ]; then
    if [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || echo 0)" = "1" ]; then
      _arch="arm64"
    fi
  fi
  case "$_arch" in
    arm64|aarch64) printf 'arm64' ;;
    x86_64|amd64)  printf 'amd64' ;;
    *)             err "unsupported architecture: $_arch (supported: arm64, amd64)" ;;
  esac
}

resolve_latest_tag() {
  _url="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/${REPO}/releases/latest")"
  _tag="${_url##*/}"
  if [ -z "$_tag" ] || [ "$_tag" = "latest" ] || [ "$_tag" = "releases" ]; then
    err "could not determine latest release tag from ${_url}"
  fi
  printf '%s' "$_tag"
}

sha256_file() {
  _file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$_file" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$_file" | awk '{print $1}'
  elif command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 "$_file" | awk '{print $NF}'
  else
    err "no SHA-256 tool found (need sha256sum, shasum, or openssl)"
  fi
}

OS="$(detect_os)"
ARCH="$(detect_arch "$OS")"

if [ -z "$VERSION" ]; then
  say "Resolving latest dxh release..."
  TAG="$(resolve_latest_tag)"
else
  case "$VERSION" in
    v*) TAG="$VERSION" ;;
    *)  TAG="v${VERSION}" ;;
  esac
fi

VER="${TAG#v}"
ARCHIVE="dxh_${VER}_${OS}_${ARCH}.tar.gz"
BASE_URL="https://github.com/${REPO}/releases/download/${TAG}"

TMPDIR="$(mktemp -d)"
cleanup() {
  rm -rf "$TMPDIR"
}
trap cleanup EXIT INT TERM

say "Downloading dxh ${TAG} (${OS}/${ARCH})..."
curl -fsSL "${BASE_URL}/${ARCHIVE}" -o "${TMPDIR}/${ARCHIVE}"
curl -fsSL "${BASE_URL}/checksums.txt" -o "${TMPDIR}/checksums.txt"

EXPECTED_SHA="$(awk -v name="$ARCHIVE" '{ f=$2; sub(/^\*/, "", f); if (f == name) { print $1; exit } }' "${TMPDIR}/checksums.txt")"
[ -n "$EXPECTED_SHA" ] || err "checksum for ${ARCHIVE} not found in checksums.txt"

ACTUAL_SHA="$(sha256_file "${TMPDIR}/${ARCHIVE}")"
if [ "$ACTUAL_SHA" != "$EXPECTED_SHA" ]; then
  err "SHA-256 mismatch for ${ARCHIVE} (expected ${EXPECTED_SHA}, got ${ACTUAL_SHA})"
fi
say "Verified SHA-256 checksum."

tar -xzf "${TMPDIR}/${ARCHIVE}" -C "$TMPDIR"
[ -f "${TMPDIR}/dxh" ] || err "dxh binary not found inside ${ARCHIVE}"

mkdir -p "$INSTALL_DIR"
TMP_BIN="${INSTALL_DIR}/.dxh.install.$$"
cp "${TMPDIR}/dxh" "$TMP_BIN"
chmod 755 "$TMP_BIN"
mv -f "$TMP_BIN" "${INSTALL_DIR}/dxh"

INSTALLED_VER="$("${INSTALL_DIR}/dxh" version 2>/dev/null || printf 'dxh %s' "$TAG")"
say "Installed ${INSTALLED_VER} to ${INSTALL_DIR}/dxh"

case ":${PATH}:" in
  *":${INSTALL_DIR}:"*)
    ;;
  *)
    say ""
    say "Note: ${INSTALL_DIR} is not in your PATH. Add it with:"
    say "  export PATH=\"${INSTALL_DIR}:\$PATH\""
    ;;
esac

say ""
say "Tip: install the bundled agent skill for agy, claude, and codex:"
say "  dxh skill install"
