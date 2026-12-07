#!/bin/sh
set -eu
here=$(cd "$(dirname "$0")/.." && pwd)
src="${PLUGIN_DIR:-$here/../shadowsync-obsidian-plugin}"
dst="$here/internal/obsidianplugin/shadowsync"
for f in manifest.json main.js styles.css; do
	if [ "${1:-}" = "--check" ]; then
		cmp -s "$src/$f" "$dst/$f" || { echo "out of date: $f (run scripts/sync-plugin.sh)"; exit 1; }
	else
		cp "$src/$f" "$dst/$f"
	fi
done
[ "${1:-}" = "--check" ] && echo "embedded plugin matches $src" || echo "copied plugin $(sed -n 's/.*"version": *"\([^"]*\)".*/\1/p' "$dst/manifest.json") into $dst"
