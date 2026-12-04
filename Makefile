VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

# CGO is off until tree-sitter arrives (milestone M3).
export CGO_ENABLED ?= 0

.PHONY: build test vet fmt check size clean

build:
	go build -trimpath -ldflags '$(LDFLAGS)' -o bin/ezh ./cmd/ezh

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -l -w .

check: vet test

# Size budget: binary <= 15 MB (docs/ARCHITECTURE.md, section 1).
size: build
	@ls -lh bin/ezh | awk '{print "bin/ezh:", $$5}'

clean:
	rm -rf bin
