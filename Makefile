.PHONY: all build run clean

all: build

build:
	go mod tidy
	mkdir -p bin
	go build -o bin/beads-api main.go

run: build
	./bin/beads-api

clean:
	rm -rf bin
