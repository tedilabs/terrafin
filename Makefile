VERSION ?= dev-$(shell git describe --always --dirty --exclude '*' 2>/dev/null || echo local)
COMMIT_TIME := $(shell git log -1 --format=%ct 2>/dev/null || echo 0)
export VERSION COMMIT_TIME

.PHONY: build test check dist demo smoke

build:
	@CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$$VERSION -X main.commitTime=$$COMMIT_TIME" -o bin/terrafin ./cmd/terrafin

demo: build
	@sh scripts/demo.sh

test:
	go test ./...

smoke: build
	TERRAFIN_SMOKE=1 go test -count=1 -run '^TestTerminalWorkflow$$' -timeout 3m ./cmd/terrafin

check:
	@files="$$(gofmt -l cmd internal)" && { test -z "$$files" || { echo "$$files"; exit 1; }; }
	go vet ./...
	go test -race ./...

dist:
	sh scripts/dist.sh
