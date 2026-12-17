GO ?= GO111MODULE=on CGO_ENABLED=0 go
GO_TEST ?= CGO_ENABLED=1 go
GOOS ?= $(shell $(GO) version | cut -d' ' -f4 | cut -d'/' -f1)
GOARCH ?= $(shell $(GO) version | cut -d' ' -f4 | cut -d'/' -f2)

CMD_GO_FILES ?= ./cmd/flakehash

export GO111MODULE=on

GRYPE ?= grype

BIN_DIR = $(shell pwd)/bin
TEST_DIR = $(shell pwd)/coverage

clean:
	@rm -rf ${BIN_DIR}
	@rm -rf ${TEST_DIR}
	@$(GO) clean -testcache

dependencies:
	$(GO) mod download

checkstyle:
	golangci-lint cache clean
	golangci-lint run

checkstyle-fix:
	golangci-lint cache clean
	golangci-lint run --fix

test:
	$(GO_TEST) test -race -shuffle on -v ./...
test-coverage:
	@mkdir -p ${TEST_DIR}
	$(GO_TEST) test -coverprofile ${TEST_DIR}/coverage.out -race -shuffle on -v ./...
	@grep -v -E "_generated.go|_test.go|main.go" ${TEST_DIR}/coverage.out > ${TEST_DIR}/coverage.final.out || true
	$(GO_TEST) tool cover -func=${TEST_DIR}/coverage.final.out

scan:
	@NO_COLOR=1 $(GRYPE) -v -o table --file bin/grype.txt --fail-on critical bin/ || true
	@cat ./bin/grype.txt

security:
	govulncheck ./... || true

build:
	$(GO) build -trimpath -ldflags="-s -w" -o ${BIN_DIR}/flakehash-${GOOS}-${GOARCH} ${CMD_GO_FILES}

build-all: build-darwin-amd64 build-darwin-arm64 build-linux-amd64 build-linux-arm64

build-darwin-amd64:
	GOOS=darwin GOARCH=amd64 $(GO) build -trimpath -ldflags="-s -w" -o ${BIN_DIR}/flakehash-darwin-amd64 ${CMD_GO_FILES}
build-darwin-arm64:
	GOOS=darwin GOARCH=arm64 $(GO) build -trimpath -ldflags="-s -w" -o ${BIN_DIR}/flakehash-darwin-arm64 ${CMD_GO_FILES}
build-linux-amd64:
	GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags="-s -w" -o ${BIN_DIR}/flakehash-linux-amd64 ${CMD_GO_FILES}
build-linux-arm64:
	GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags="-s -w" -o ${BIN_DIR}/flakehash-linux-arm64 ${CMD_GO_FILES}

dev-server:
	$(GO) run ${CMD_GO_FILES}

.PHONY: clean \
	dependencies \
	checkstyle \
	checkstyle-fix \
	test test-coverage \
	scan \
	security \
	build build-all \
	build-darwin-amd64 build-darwin-arm64 \
	build-linux-amd64 build-linux-arm64 \
	dev-server
