VERSION ?= dev-$(shell git describe --always --dirty --exclude '*' 2>/dev/null || echo local)
export VERSION

.PHONY: build test check dist

build:
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$$VERSION" -o bin/terrafin ./cmd/terrafin

test:
	go test ./...

check:
	@files="$$(gofmt -l cmd internal)" && { test -z "$$files" || { echo "$$files"; exit 1; }; }
	go vet ./...
	go test -race ./...

dist:
	sh scripts/dist.sh
