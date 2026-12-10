BIN := build/ssmt
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build test test-linux lint fmt clean macos-app ui-demo hooks bump

build:
	go build -ldflags "-X ssm-tunnel/internal/cli.Version=$(VERSION)" -o $(BIN) ./cmd/ssmt

# The tray app (ui) is a Go module of its own, so ./... leaves it out: it is tested and vetted separately.
test:
	go test -race ./...
	cd ui && go test -count=1 ./...

# Run tests in a Linux container (needs Docker; no -race, see tools/test-linux.sh)
test-linux:
	tools/test-linux.sh

# third_party/ is kept exactly as upstream wrote it, so it is left out of formatting.
GOFILES = $$(git ls-files '*.go' | grep -v '^third_party/')

# The tray app's macOS files need cgo, so they are vetted on macOS; Windows and Linux are vetted cross-compiled.
lint:
	@test -z "$$(gofmt -l $(GOFILES))" || (gofmt -l $(GOFILES) && exit 1)
	go vet ./...
	cd ui && go vet ./... && GOOS=windows go vet ./... && GOOS=linux CGO_ENABLED=0 go vet ./...

fmt:
	gofmt -w $(GOFILES)

clean:
	rm -rf build dist

# macOS tray app: build/SSM Tunnel.app, the one entry point for local builds, CI and the release
# (ui/packaging/macos/build-app.sh does the work; needs the Xcode command line tools; UNIVERSAL=1 for arm64 + x86_64)
macos-app:
	VERSION=$(VERSION) ui/packaging/macos/build-app.sh build

# The tray app with made-up demo data, without the core or AWS (tools/demostate)
ui-demo:
	go run ./tools/demostate build/demo.json
	cd ui && SSMT_UI_DEMO=../build/demo.json go run .

# Git hooks from tools/git-hooks (English-only commit messages)
hooks:
	git config core.hooksPath tools/git-hooks

# Next version from the Conventional Commits since the last tag: updates CHANGELOG.md, commits and tags (see .cz.toml)
bump:
	cz bump
