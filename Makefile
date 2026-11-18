BIN := build/ssmt
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build test lint fmt clean

build:
	go build -ldflags "-X ssm-tunnel/internal/cli.Version=$(VERSION)" -o $(BIN) ./cmd/ssmt

test:
	go test -race ./...

lint:
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)
	go vet ./...

fmt:
	gofmt -w .

clean:
	rm -rf build dist
