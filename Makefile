VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

export CGO_ENABLED ?= 1

MAX_SIZE_BYTES := 15728640

.PHONY: build test test-pure vet fmt check size size-check package clean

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

size-check: build
	@bytes=$$(wc -c < bin/ezh | tr -d ' '); \
	echo "bin/ezh: $$bytes bytes (limit $(MAX_SIZE_BYTES))"; \
	if [ "$$bytes" -gt "$(MAX_SIZE_BYTES)" ]; then \
		echo "bin/ezh exceeds 15 MiB size budget" >&2; \
		exit 1; \
	fi

package: build
	@ver="$(VERSION)"; ver="$${ver#v}"; \
	goos="$$(go env GOOS)"; \
	goarch="$$(go env GOARCH)"; \
	archive="ezh_$${ver}_$${goos}_$${goarch}.tar.gz"; \
	rm -rf dist/stage; \
	mkdir -p dist/stage; \
	cp bin/ezh LICENSE README.md dist/stage/; \
	tar -C dist/stage -czf "dist/$${archive}" ezh LICENSE README.md; \
	rm -rf dist/stage; \
	(cd dist && (command -v sha256sum >/dev/null 2>&1 && LC_ALL=C sha256sum ezh_*.tar.gz || LC_ALL=C shasum -a 256 ezh_*.tar.gz) > checksums.txt); \
	echo "dist/$${archive}"

clean:
	rm -rf bin dist
