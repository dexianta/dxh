VERSION ?= 0.2.29
PREFIX  ?= $(HOME)/.local/bin
LDFLAGS  = -s -w -X github.com/dexianta/dxh/internal/core.Version=$(VERSION)

.PHONY: build install test vet release clean

build:
	go build -ldflags "$(LDFLAGS)" -o ./dxh.new ./cmd/dxh && mv -f ./dxh.new ./dxh

install: build
	mkdir -p "$(PREFIX)"
	cp -f ./dxh "$(PREFIX)/dxh"
	chmod +x "$(PREFIX)/dxh"

vet:
	go vet ./...

test:
	go test -race -count=1 ./...

release:
	rm -rf dist
	mkdir -p dist
	@for pair in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64; do \
		os=$${pair%/*}; arch=$${pair#*/}; \
		echo "Building $$os/$$arch..."; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -ldflags "$(LDFLAGS)" -o dist/dxh ./cmd/dxh; \
		tar -czf "dist/dxh_$(VERSION)_$${os}_$${arch}.tar.gz" -C dist dxh; \
		rm -f dist/dxh; \
	done
	cd dist && shasum -a 256 *.tar.gz > checksums.txt

clean:
	rm -rf dist ./dxh ./dxh.new
