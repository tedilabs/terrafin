#!/bin/sh
# Build a local bundle for each supported OS and architecture. No upload.
set -eu

case "$VERSION" in
    ""|*[!a-zA-Z0-9._+-]*) echo "Invalid VERSION" >&2; exit 1 ;;
esac
mkdir -p dist
tmp=$(mktemp -d dist/.build.XXXXXXXX)
cleanup() {
    for file in "$tmp"/*; do
        if [ -f "$file" ]; then rm "$file"; fi
    done
    rmdir "$tmp"
}
trap cleanup EXIT
export TZ=UTC COPYFILE_DISABLE=1 CGO_ENABLED=0
case "$(tar --version)" in
    *bsdtar*) set -- --uid 0 --gid 0 --uname root --gname root ;;
    *) set -- --owner=0 --group=0 --numeric-owner ;;
esac
for os in darwin linux; do
    for arch in amd64 arm64; do
        name="terrafin_${VERSION}_${os}_${arch}.tar.gz"
        echo "Building $name"
        GOOS=$os GOARCH=$arch go build -trimpath -buildvcs=false \
            -ldflags "-s -w -X main.version=$VERSION -X main.commitTime=${COMMIT_TIME:-0}" -o "$tmp/terrafin" ./cmd/terrafin
        chmod 755 "$tmp/terrafin"
        touch -t 200001010000.00 "$tmp/terrafin"
        tar --format=ustar "$@" -cf "$tmp/bundle.tar" -C "$tmp" terrafin
        gzip -n -c "$tmp/bundle.tar" >"$tmp/$name"
    done
done
(
    cd "$tmp"
    if command -v sha256sum >/dev/null; then
        sha256sum ./*.tar.gz >SHA256SUMS
    else
        shasum -a 256 ./*.tar.gz >SHA256SUMS
    fi
)
mv "$tmp"/*.tar.gz "$tmp/SHA256SUMS" dist/
