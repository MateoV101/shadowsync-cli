#!/bin/sh
set -eu

OWNER=MateoV101
REPO=shadowsync-cli
BASE=${SS_RELEASES_URL:-https://github.com}
BASE=${BASE%/}
case "$BASE" in
	https://*) ;;
	*)
		if ! printf '%s\n' "$BASE" | grep -Eq '^http://(localhost|127(\.[0-9]{1,3}){3}|\[::1\])(:[0-9]+)?(/|$)'; then
			printf '%s\n' "SS_RELEASES_URL must be https:// (or http:// to localhost): $BASE" >&2
			exit 1
		fi
		;;
esac
VERSION=${SS_VERSION:-}
ARCHIVE=
CHECKSUMS=

if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then G='\033[32m' Y='\033[33m' R='\033[31m' N='\033[0m'; else G= Y= R= N=; fi
say() { printf '%s\n' "$*"; }
ok() { printf "${G}✓${N} %s\n" "$*"; }
warn() { printf "${Y}!${N} %s\n" "$*" >&2; }
die() { printf "${R}✗${N} %s\n" "$*" >&2; exit 1; }

usage() {
	say "Install ShadowSync's ss command."
	say ""
	say "  curl -fsSL https://github.com/$OWNER/$REPO/releases/latest/download/install.sh | sh"
	say ""
	say "Options (or environment variables):"
	say "  --version 1.0.0      install this version instead of the latest (SS_VERSION)"
	say "  --archive FILE       install from a downloaded ss_<version>_<os>_<arch>.tar.gz;"
	say "                       checksums.txt must sit next to it"
	say "  SS_INSTALL_DIR=DIR   install ss into this folder"
	say "  SS_FORCE=1           also replace a symlinked development install"
}

while [ $# -gt 0 ]; do
	case "$1" in
		--version) [ $# -ge 2 ] || die "--version needs a value"; VERSION=$2; shift 2 ;;
		--version=*) VERSION=${1#*=}; shift ;;
		--archive) [ $# -ge 2 ] || die "--archive needs a file"; ARCHIVE=$2; shift 2 ;;
		--archive=*) ARCHIVE=${1#*=}; shift ;;
		-h|--help) usage; exit 0 ;;
		*) die "unknown option $1 (see --help)" ;;
	esac
done
VERSION=${VERSION#v}

case "$(uname -s)" in
	Darwin) OS=darwin ;;
	Linux) OS=linux ;;
	*) die "this installer is for macOS and Linux; on Windows use install.ps1" ;;
esac
case "$(uname -m)" in
	x86_64|amd64) ARCH=amd64 ;;
	arm64|aarch64) ARCH=arm64 ;;
	*) die "unsupported CPU $(uname -m)" ;;
esac

if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null 2>&1; then
	sha256() { shasum -a 256 "$1" | cut -d' ' -f1; }
else
	die "need sha256sum or shasum to check the download"
fi

fetch() {
	case $1 in https://*) proto='=https' ;; *) proto='=https,http' ;; esac
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --proto "$proto" --proto-redir "$proto" -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		case $1 in https://*) wget -q --https-only -O "$2" "$1" ;; *) wget -q -O "$2" "$1" ;; esac
	else
		die "need curl or wget"
	fi
}

TMP=$(mktemp -d 2>/dev/null || mktemp -d -t ss-install)
trap 'rm -rf "$TMP"' EXIT INT TERM

if [ -n "$ARCHIVE" ]; then
	[ -f "$ARCHIVE" ] || die "$ARCHIVE not found"
	CHECKSUMS=$(dirname "$ARCHIVE")/checksums.txt
	[ -f "$CHECKSUMS" ] || die "checksums.txt must be next to $ARCHIVE"
	NAME=$(basename "$ARCHIVE")
	cp "$ARCHIVE" "$TMP/$NAME"
	cp "$CHECKSUMS" "$TMP/checksums.txt"
else
	if [ -n "$VERSION" ]; then
		REL="$BASE/$OWNER/$REPO/releases/download/v$VERSION"
	else
		REL="$BASE/$OWNER/$REPO/releases/latest/download"
	fi
	fetch "$REL/checksums.txt" "$TMP/checksums.txt" || die "couldn't download checksums.txt from $REL"
	NAME=$(awk -v s="_${OS}_${ARCH}.tar.gz" '{ n=$2; sub(/^\*/, "", n) } index(n, "ss_") == 1 && substr(n, length(n)-length(s)+1) == s { print n; exit }' "$TMP/checksums.txt")
	[ -n "$NAME" ] || die "this release has no ss for $OS/$ARCH"
	say "Downloading $NAME"
	fetch "$REL/$NAME" "$TMP/$NAME" || die "couldn't download $NAME"
fi

WANT=$(awk -v n="$NAME" '{ f=$2; sub(/^\*/, "", f) } f == n { print tolower($1); exit }' "$TMP/checksums.txt")
[ -n "$WANT" ] || die "$NAME isn't listed in checksums.txt"
GOT=$(sha256 "$TMP/$NAME")
[ "$GOT" = "$WANT" ] || die "$NAME doesn't match its checksum: not installing it"
ok "checksum verified"

mkdir "$TMP/x"
tar -xzf "$TMP/$NAME" -C "$TMP/x"
NEW=$(find "$TMP/x" -type f -name ss | head -1)
[ -n "$NEW" ] || die "$NAME has no ss binary"
chmod 755 "$NEW"
NEWV=$("$NEW" --version 2>/dev/null || true)
case "$NEWV" in
	"ss "*) ;;
	*) die "the downloaded ss doesn't run on this machine" ;;
esac

is_ss() {
	"$1" --version 2>/dev/null | head -1 | grep -Eq '^ss (dev|v?[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?)$'
}

TARGET=
if [ -n "${SS_INSTALL_DIR:-}" ]; then
	mkdir -p "$SS_INSTALL_DIR"
	TARGET="$(cd "$SS_INSTALL_DIR" && pwd)/ss"
elif CUR=$(command -v ss 2>/dev/null) && [ -n "$CUR" ] && [ -f "$CUR" ]; then
	if ! is_ss "$CUR"; then
		:
	elif [ -L "$CUR" ] && [ "${SS_FORCE:-}" != 1 ]; then
		[ "$CUR" = "$HOME/.local/bin/ss" ] || warn "$CUR is a symlink (a development install?); leaving it and installing to ~/.local/bin (SS_FORCE=1 replaces it)"
	elif [ -w "$(dirname "$CUR")" ]; then
		TARGET=$CUR
	fi
fi
if [ -z "$TARGET" ]; then
	TARGET="$HOME/.local/bin/ss"
	mkdir -p "$HOME/.local/bin"
fi
if [ -e "$TARGET" ] && ! is_ss "$TARGET" && [ "${SS_FORCE:-}" != 1 ]; then
	die "$TARGET exists and isn't ShadowSync's ss (it doesn't print \"ss <version>\" for --version); not replacing it. Set SS_INSTALL_DIR to install elsewhere, or SS_FORCE=1 to replace it"
fi
if [ -L "$TARGET" ] && [ "${SS_FORCE:-}" != 1 ]; then
	die "$TARGET is a symlink (a development install?); not replacing it. Set SS_INSTALL_DIR to install elsewhere, or SS_FORCE=1 to replace it"
fi
if [ -L "$TARGET" ]; then
	TARGET=$(cd "$(dirname "$TARGET")" && cd "$(dirname "$(readlink "$TARGET")")" && pwd)/$(basename "$(readlink "$TARGET")")
fi
DIR=$(dirname "$TARGET")
NEWFILE=$(mktemp "$DIR/.ss.new.XXXXXX") || die "can't write to $DIR"
trap 'rm -rf "$TMP"; rm -f "$NEWFILE"' EXIT INT TERM
cp "$NEW" "$NEWFILE"
chmod 755 "$NEWFILE"
mv -f "$NEWFILE" "$TARGET"
ok "installed $("$TARGET" --version) at $TARGET"
LINK="$DIR/shadowsync"
if [ ! -e "$LINK" ] && [ ! -L "$LINK" ]; then
	ln -s "$(basename "$TARGET")" "$LINK" && ok "shadowsync is the same command, for when another ss comes first on your PATH: $LINK"
elif [ ! -L "$LINK" ] || ! is_ss "$LINK"; then
	warn "$LINK exists and isn't a link to ShadowSync's ss; leaving it"
fi

FIRST=$(command -v ss 2>/dev/null || true)
CMD=ss
if [ -n "$FIRST" ] && [ "$FIRST" != "$TARGET" ] && ! is_ss "$FIRST" && is_ss "$LINK"; then
	CMD=shadowsync
fi
case ":$PATH:" in
	*":$DIR:"*) ;;
	*) warn "$DIR isn't on your PATH" ;;
esac
if [ -n "$FIRST" ] && [ "$FIRST" != "$TARGET" ]; then
	if is_ss "$FIRST"; then
		warn "an older ShadowSync ss at $FIRST comes first on your PATH, so typing ss runs that one"
	elif [ "$OS" = linux ]; then
		warn "another ss ($FIRST) comes first on your PATH and isn't ShadowSync's (on Linux it's usually iproute2's socket tool), so typing ss runs that one; type shadowsync instead, it's the same command"
	else
		warn "another ss ($FIRST) comes first on your PATH and isn't ShadowSync's, so typing ss runs that one; type shadowsync instead, it's the same command"
	fi
fi
if [ "$FIRST" != "$TARGET" ]; then
	warn "put $DIR first on your PATH: add this line to your shell profile (~/.zshrc or ~/.bashrc):"
	say "    export PATH=\"$DIR:\$PATH\""
fi

"$TARGET" update --finish </dev/null || warn "couldn't refresh the Obsidian plugin; ss open does it the next time"

say ""
[ "$FIRST" = "$TARGET" ] || say "Open a new terminal (or run: export PATH=\"$DIR:\$PATH\"), then check with: ss --version (or shadowsync --version)"
CFG=$("$TARGET" config path 2>/dev/null || true)
if [ -z "$CFG" ] || [ ! -f "$(dirname "$CFG")/profile.json" ]; then
	say "Next: ask your ShadowSync admin for a device code, then run"
	say "    $CMD login <server> <device code>"
fi
