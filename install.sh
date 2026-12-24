#!/bin/sh
# envman installer: downloads a release binary from GitHub and verifies its
# SHA-256 checksum before installing it.
#
#   curl -fsSL https://raw.githubusercontent.com/novskidev/envman/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/novskidev/envman/main/install.sh | sh -s -- 0.6.0
#
# Environment:
#   ENVMAN_INSTALL_DIR  where to install (default /usr/local/bin, else ~/.local/bin)
#   ENVMAN_REPO         GitHub repo (default novskidev/envman)
#   ENVMAN_BASE_URL     download base URL instead of GitHub Releases (mirrors, testing)
#   ENVMAN_INSECURE_SKIP_VERIFY=1  install even if checksums.txt is missing
set -eu

REPO="${ENVMAN_REPO:-novskidev/envman}"
VERSION="${1:-latest}"
VERSION="${VERSION#v}"
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
EXT=""

case "$OS" in
  linux|darwin) ;;
  mingw*|msys*|cygwin*) OS="windows"; EXT=".exe" ;;
  *) echo "error: unsupported OS: $OS" >&2; exit 1 ;;
esac

case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) echo "error: unsupported arch: $ARCH" >&2; exit 1 ;;
esac

if [ -n "${ENVMAN_BASE_URL:-}" ]; then
  BASE="${ENVMAN_BASE_URL%/}"
elif [ "$VERSION" = "latest" ]; then
  BASE="https://github.com/$REPO/releases/latest/download"
else
  BASE="https://github.com/$REPO/releases/download/v${VERSION}"
fi
ASSET="envman-${OS}-${ARCH}${EXT}"

DEST="${ENVMAN_INSTALL_DIR:-/usr/local/bin}"
if [ ! -w "$DEST" ]; then
  if [ -n "${ENVMAN_INSTALL_DIR:-}" ]; then
    mkdir -p "$DEST" 2>/dev/null || true
  fi
  if [ ! -w "$DEST" ]; then
    DEST="$HOME/.local/bin"
    mkdir -p "$DEST"
  fi
fi

# pre_checksums: releases before v0.6.0 were published without checksums.txt
pre_checksums() {
  case "$1" in
    0.[0-5].*) return 0 ;;
    *) return 1 ;;
  esac
}

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

echo "downloading $BASE/$ASSET"
curl -fsSL "$BASE/$ASSET" -o "$TMP/$ASSET"

# Verify the checksum. Releases before v0.6.0 have no checksums.txt.
if curl -fsSL "$BASE/checksums.txt" -o "$TMP/checksums.txt" 2>/dev/null; then
  WANT="$(awk -v f="$ASSET" '$2 == f || $2 == "*"f { print $1 }' "$TMP/checksums.txt")"
  if [ -z "$WANT" ]; then
    echo "error: $ASSET is not listed in checksums.txt" >&2
    exit 1
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    GOT="$(sha256sum "$TMP/$ASSET" | awk '{ print $1 }')"
  elif command -v shasum >/dev/null 2>&1; then
    GOT="$(shasum -a 256 "$TMP/$ASSET" | awk '{ print $1 }')"
  else
    echo "error: need sha256sum or shasum to verify the download" >&2
    exit 1
  fi
  if [ "$GOT" != "$WANT" ]; then
    echo "error: checksum mismatch for $ASSET" >&2
    echo "  expected $WANT" >&2
    echo "  got      $GOT" >&2
    exit 1
  fi
  echo "checksum ok ($GOT)"
elif [ "${ENVMAN_INSECURE_SKIP_VERIFY:-}" = "1" ] || pre_checksums "$VERSION"; then
  echo "warning: no checksums.txt for this release, skipping verification" >&2
else
  echo "error: checksums.txt is missing, so the download can't be verified" >&2
  echo "  (set ENVMAN_INSECURE_SKIP_VERIFY=1 to install anyway)" >&2
  exit 1
fi

install -m 0755 "$TMP/$ASSET" "$DEST/envman$EXT"
echo "installed envman to $DEST/envman$EXT"
case ":$PATH:" in
  *":$DEST:"*) ;;
  *) echo "note: $DEST is not in your PATH" ;;
esac
