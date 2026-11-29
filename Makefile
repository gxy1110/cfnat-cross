VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
BT      ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS  = -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.buildTime=$(BT)

.PHONY: build test vet fmt dist clean run

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o cfnat .

test:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

dist:
	./scripts/build.sh

run: build
	./cfnat run

clean:
	rm -rf dist data .tmpdata cfnat cfnat.exe
