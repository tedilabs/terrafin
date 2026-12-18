VERSION ?= dev-$(shell git describe --always --dirty --exclude '*' 2>/dev/null || echo local)
export VERSION

.PHONY: build test check dist demo

build:
	@CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$$VERSION" -o bin/terrafin ./cmd/terrafin

demo: build
	@sh scripts/demo.sh

test:
	go test ./...

check:
	@files="$$(gofmt -l cmd internal)" && { test -z "$$files" || { echo "$$files"; exit 1; }; }
	go vet ./...
	go test -race ./...

dist:
	sh scripts/dist.sh
