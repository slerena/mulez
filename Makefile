BIN := bin
VERSION_FILE := $(CURDIR)/.build-version
VERSION = $(shell cat $(VERSION_FILE) 2>/dev/null || echo 1.0.60)
LDFLAGS = -X mulez/internal/version.Version=$(VERSION)

.PHONY: all build test race vet clean version fake daemon hash \
	build-darwin-arm64 build-darwin-amd64 build-linux-amd64 build-linux-arm64 build-windows-amd64

all: build

build: version fake daemon hash

version:
	@./scripts/build-version.sh

fake: version
	@mkdir -p $(BIN)
	go build -ldflags "$(LDFLAGS)" -o $(BIN)/mulez-fake ./cmd/mulez-fake

daemon: version
	@mkdir -p $(BIN)
	go build -ldflags "$(LDFLAGS)" -o $(BIN)/mulezd ./cmd/mulezd

hash: version
	@mkdir -p $(BIN)
	go build -ldflags "$(LDFLAGS)" -o $(BIN)/mulez-hash ./cmd/mulez-hash

test:
	go test ./...

race:
	go test -race ./...

vet:
	go vet ./...

clean:
	rm -rf $(BIN)

build-darwin-arm64: version
	@mkdir -p $(BIN)/darwin-arm64
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o $(BIN)/darwin-arm64/mulezd ./cmd/mulezd
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o $(BIN)/darwin-arm64/mulez-fake ./cmd/mulez-fake
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o $(BIN)/darwin-arm64/mulez-hash ./cmd/mulez-hash

build-darwin-amd64: version
	@mkdir -p $(BIN)/darwin-amd64
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(BIN)/darwin-amd64/mulezd ./cmd/mulezd
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(BIN)/darwin-amd64/mulez-fake ./cmd/mulez-fake
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(BIN)/darwin-amd64/mulez-hash ./cmd/mulez-hash

build-linux-amd64: version
	@mkdir -p $(BIN)/linux-amd64
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(BIN)/linux-amd64/mulezd ./cmd/mulezd
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(BIN)/linux-amd64/mulez-fake ./cmd/mulez-fake
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(BIN)/linux-amd64/mulez-hash ./cmd/mulez-hash

build-linux-arm64: version
	@mkdir -p $(BIN)/linux-arm64
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o $(BIN)/linux-arm64/mulezd ./cmd/mulezd
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o $(BIN)/linux-arm64/mulez-fake ./cmd/mulez-fake
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o $(BIN)/linux-arm64/mulez-hash ./cmd/mulez-hash

build-windows-amd64: version
	@mkdir -p $(BIN)/windows-amd64
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(BIN)/windows-amd64/mulezd.exe ./cmd/mulezd
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(BIN)/windows-amd64/mulez-fake.exe ./cmd/mulez-fake
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(BIN)/windows-amd64/mulez-hash.exe ./cmd/mulez-hash
