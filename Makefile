.PHONY: web build test vet

# Build the Svelte panel into web/dist (embedded by `go build`).
web:
	cd web && npm ci && npm run build

# VERSION comes from the nearest git tag (e.g. v0.1.0, or v0.1.0-3-gabc1234
# after it); override with `make build VERSION=v0.1.0`.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

build: web
	go build -ldflags "-X main.version=$(VERSION)" -o macharbor ./cmd/macharbor

test:
	go test ./...
	cd web && npm test

vet:
	go vet ./...
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)
