VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

export CGO_ENABLED ?= 1

.PHONY: build test test-pure vet fmt check size clean

build:
	go build -trimpath -ldflags '$(LDFLAGS)' -o bin/ezh ./cmd/ezh

test:
	go test ./...

test-pure:
	CGO_ENABLED=0 go test -tags notreesitter ./...

vet:
	go vet ./...

fmt:
	gofmt -l -w .

check: vet test test-pure

# Size budget: binary <= 15 MB (docs/ARCHITECTURE.md, section 1).
size: build
	@ls -lh bin/ezh | awk '{print "bin/ezh:", $$5}'

clean:
	rm -rf bin
