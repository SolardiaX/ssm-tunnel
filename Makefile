BIN := build/ssmt
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build test test-linux lint fmt clean macos-app

build:
	go build -ldflags "-X ssm-tunnel/internal/cli.Version=$(VERSION)" -o $(BIN) ./cmd/ssmt

test:
	go test -race ./...

# 在 Linux 容器里跑测试（需要 Docker；不带 -race，见 tools/test-linux.sh）
test-linux:
	tools/test-linux.sh

lint:
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)
	go vet ./...

fmt:
	gofmt -w .

clean:
	rm -rf build dist ui/macos/.build

# macOS 托盘 app（需要 Xcode；不改系统的 xcode-select，用 DEVELOPER_DIR 指定）
macos-app:
	VERSION=$(VERSION) ui/macos/build-app.sh build
