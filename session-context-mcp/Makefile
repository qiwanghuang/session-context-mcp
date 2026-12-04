export GOMODCACHE := $(CURDIR)/.cache/mod
export GOCACHE := $(CURDIR)/.cache/build

.PHONY: build test verify verify-magpie

build:
	go build -o bin/session-context-mcp .

test:
	go test -race ./...
	go vet ./...

verify: build
	python3 scripts/verify_stdio.py

verify-magpie:
	python3 scripts/verify_magpie.py
