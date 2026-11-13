VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

.PHONY: build test e2e race lint clean

build:
	go build -ldflags "$(LDFLAGS)" -o bin/cloudferry ./cmd/cloudferry

test:
	go test ./...

e2e:
	go test -count=1 ./test/e2e/

race:
	go test -race ./...

lint:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	go vet ./...

clean:
	rm -rf bin dist
