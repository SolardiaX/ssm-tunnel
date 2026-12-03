BIN := build/ssmt
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build test test-linux lint fmt clean macos-app hooks bump

build:
	go build -ldflags "-X ssm-tunnel/internal/cli.Version=$(VERSION)" -o $(BIN) ./cmd/ssmt

test:
	go test -race ./...

# Run tests in a Linux container (needs Docker; no -race, see tools/test-linux.sh)
test-linux:
	tools/test-linux.sh

# third_party/ is kept exactly as upstream wrote it, so it is left out of formatting.
GOFILES = $$(git ls-files '*.go' | grep -v '^third_party/')

lint:
	@test -z "$$(gofmt -l $(GOFILES))" || (gofmt -l $(GOFILES) && exit 1)
	go vet ./...

fmt:
	gofmt -w $(GOFILES)

clean:
	rm -rf build dist ui/macos/.build

# macOS tray app (needs Xcode; selected via DEVELOPER_DIR without changing the system xcode-select)
macos-app:
	VERSION=$(VERSION) ui/macos/build-app.sh build

# Git hooks from tools/git-hooks (English-only commit messages)
hooks:
	git config core.hooksPath tools/git-hooks

# Next version from the Conventional Commits since the last tag: updates CHANGELOG.md, commits and tags (see .cz.toml)
bump:
	cz bump
