VERSION      ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT       ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE         ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
BD_VERSION   ?= $(shell awk -F= '/^ARG BD_VERSION=/{print $$2; exit}' Dockerfile)
DOLT_VERSION ?= $(shell awk -F= '/^ARG DOLT_VERSION=/{print $$2; exit}' Dockerfile)
LDFLAGS       = -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE) -X main.bdVersion=$(BD_VERSION) -X main.doltVersion=$(DOLT_VERSION)

.PHONY: all build build-ui build-go run test vet lint fmt fmt-check check diagram clean

all: build

build: build-ui build-go

build-ui:
	cd ui && npm ci && npm run build

build-go:
	mkdir -p bin
	go build -ldflags "$(LDFLAGS)" -o bin/beads-api .

run: build
	$(if $(PORT),PORT=$(PORT) )./bin/beads-api

test:
	go test -race ./...

vet:
	go vet ./...

lint:
	golangci-lint run ./...

fmt:
	gofmt -s -w .

fmt-check:
	@out="$$(gofmt -s -l .)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

# Quality gate for Go changes: formatting, vet, lint, tests.
check: fmt-check vet lint test

diagram:
	gvpr -c -f ../graphviz-style/theme/luminous.gvpr -a light docs/architecture.dot | dot -Twebp -o docs/architecture-light.webp

clean:
	rm -rf bin ui/dist ui/node_modules
