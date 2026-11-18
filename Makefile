BIN := build/ssmt

.PHONY: build test lint fmt clean

build:
	go build -o $(BIN) ./cmd/ssmt

test:
	go test -race ./...

lint:
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)
	go vet ./...

fmt:
	gofmt -w .

clean:
	rm -rf build dist
