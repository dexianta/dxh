VERSION ?= $(shell sed -n 's/^var Version = "\(.*\)"/\1/p' internal/core/types.go)
PREFIX  ?= $(HOME)/.local/bin
LDFLAGS  = -s -w -X github.com/dexianta/dxh/internal/core.Version=$(VERSION)

.PHONY: build install test test-backends vet release clean pixel-web pixel-web-check pwa-icons pwa-build pwa-zip pwa-pages

build:
	go build -ldflags "$(LDFLAGS)" -o ./dxh.new ./cmd/dxh && mv -f ./dxh.new ./dxh

# Regenerate the checked-in launch icons after editing the SVG. Only this target needs librsvg.
pwa-icons:
	cd internal/remote/web/icons && for size in 180 192 512; do \
		rsvg-convert -w $$size icon.svg -o icon-$$size.png || exit 1; \
	done
	cd internal/remote/web/icons && sed 's/<g id="mark">/<g transform="translate(28 28) scale(.890625)">/' icon.svg | \
		rsvg-convert -w 512 -o icon-maskable-512.png

# Assemble internal/remote/web/index.html from modular sources in internal/remote/web/src/.
pwa-build:
	go generate ./internal/remote

# Static files only. The hosting site must proxy the relay routes on the same origin.
pwa-zip:
	mkdir -p dist
	cd internal/remote/web && zip -Xq - index.html manifest.webmanifest sw.js jsqr.min.js \
		icons/icon.svg icons/icon-180.png icons/icon-192.png icons/icon-512.png icons/icon-maskable-512.png > ../../../dist/dxh-pwa.zip
	zip -Xq dist/dxh-pwa.zip LICENSE

pwa-pages: pwa-zip
	python3 internal/remote/build_pages.py

install: build
	mkdir -p "$(PREFIX)"
	cp -f ./dxh "$(PREFIX)/.dxh.new"
	chmod +x "$(PREFIX)/.dxh.new"
	mv -f "$(PREFIX)/.dxh.new" "$(PREFIX)/dxh"

vet:
	go vet ./...

test:
	go test -race -count=1 ./...

# The TUI suite again, with every window-to-manager call going through the JSON wire form the
# dxh server will use (docs/server.md §11.1).
test-backends:
	DXH_TEST_BACKEND=codec go test -race -count=1 ./internal/tui/
	DXH_TEST_BACKEND=socket go test -race -count=1 ./internal/tui/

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
	$(MAKE) pwa-zip
	cd dist && shasum -a 256 *.tar.gz dxh-pwa.zip > checksums.txt

# The /pixel scenes as a static web gallery (web/pixel) plus the reusable pixel.js renderer:
#   make pixel-web DEST=<dir>
PIXEL_WASM_BUILD = GOOS=wasip1 GOARCH=wasm go build -trimpath -buildmode=c-shared -ldflags "-s -w"
PIXEL_WEB_FILES  = web/pixel/index.html web/pixel/gallery.css web/pixel/gallery.js web/pixel/pixel.js web/pixel/pixel-core.js

pixel-web:
	@test -n "$(DEST)" || { echo "usage: make pixel-web DEST=<dir>"; exit 2; }
	mkdir -p "$(DEST)"
	$(PIXEL_WASM_BUILD) -o "$(DEST)/pixel.wasm" ./cmd/pixelweb
	cp $(PIXEL_WEB_FILES) "$(DEST)/"
	printf 'dxh v%s %s%s\n' "$(VERSION)" "$$(git rev-parse --short HEAD)" "$$(git diff --quiet HEAD -- || echo -dirty)" > "$(DEST)/VERSION"
	@echo "pixel-web: $(DEST) ($$(cat "$(DEST)/VERSION"))"

# Checks pixel.wasm draws exactly what the native scenes draw (needs node).
pixel-web-check:
	@tmp=$$(mktemp -d) && \
	$(PIXEL_WASM_BUILD) -o "$$tmp/pixel.wasm" ./cmd/pixelweb && \
	DXH_PIXEL_REPLAY="$$tmp/native.bin" go test -count=1 -run '^TestReplay$$' ./internal/pixel >/dev/null && \
	node web/pixel/check.mjs "$$tmp/pixel.wasm" "$$tmp/web.bin" && \
	cmp "$$tmp/native.bin" "$$tmp/web.bin" && echo "pixel-web-check: wasm frames match native byte for byte ($$tmp)"

clean:
	rm -rf dist ./dxh ./dxh.new
