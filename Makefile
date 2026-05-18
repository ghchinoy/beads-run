.PHONY: all build build-ui build-go run clean

all: build

build-ui:
	cd ui && npm install && npm run build

build-go:
	go mod tidy
	mkdir -p bin
	go build -o bin/beads-api main.go

build: build-ui build-go

run: build
	./bin/beads-api

clean:
	rm -rf bin
	rm -rf ui/dist
	rm -rf ui/node_modules
