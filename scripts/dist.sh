#!/bin/sh
# Build the release archives locally without publishing them.
set -eu

case "$VERSION" in
    ""|*[!a-zA-Z0-9._+-]*) echo "Invalid VERSION" >&2; exit 1 ;;
esac

goreleaser release --snapshot --clean
mv dist/goreleaser/*.tar.gz dist/
mv dist/goreleaser/checksums.txt dist/SHA256SUMS
