#!/bin/sh
set -eu

cd "$(dirname "$0")/.."
VERSION=${1:-$(cat VERSION)}
VERSION=${VERSION#v}
OUT=${2:-dist/$VERSION}
MIN_SERVER=$(cat MIN_SERVER)
TARGETS=${TARGETS:-"darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64"}

case "$VERSION" in
	[0-9]*.[0-9]*.[0-9]*) ;;
	*) echo "bad version $VERSION" >&2; exit 1 ;;
esac

if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$1" | cut -d' ' -f1; }
else
	sha256() { shasum -a 256 "$1" | cut -d' ' -f1; }
fi

rm -rf "$OUT"
mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

for t in $TARGETS; do
	os=${t%/*}
	arch=${t#*/}
	bin=ss
	[ "$os" = windows ] && bin=ss.exe
	stage="$WORK/$os-$arch"
	mkdir -p "$stage"
	GOOS=$os GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$stage/$bin" ./cmd/ss
	cp README.md LICENSE.md THIRD_PARTY_NOTICES "$stage/"
	name="ss_${VERSION}_${os}_${arch}"
	if [ "$os" = windows ]; then
		if command -v zip >/dev/null 2>&1; then
			(cd "$stage" && zip -q -X "$OUT/$name.zip" ./*)
		else
			(cd "$stage" && python3 -m zipfile -c "$OUT/$name.zip" ./*)
		fi
	else
		tar -czf "$OUT/$name.tar.gz" -C "$stage" .
	fi
done

(cd "$OUT" && for f in ss_*; do printf '%s  %s\n' "$(sha256 "$f")" "$f"; done) > "$WORK/checksums.txt"
mv "$WORK/checksums.txt" "$OUT/checksums.txt"
printf '{"component":"ss","version":"%s","min_server":"%s"}\n' "$VERSION" "$MIN_SERVER" > "$OUT/release.json"
cp scripts/install.sh scripts/install.ps1 "$OUT/"
echo "built ss $VERSION into $OUT"
