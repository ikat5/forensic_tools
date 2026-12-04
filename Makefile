# Recovery Lab - Makefile
#
# Note: builds are scoped to ./cmd/... and ./internal/... on purpose. The lab
# generates a realistic sample source file (server.go) inside disk/sample_files,
# and scoping keeps the Go toolchain from trying to compile that sample as part
# of this module.

.PHONY: all build lab recover-photos recover-pdf recover-all clean vet test fmt web serve app

# cmd/files-recovery needs the GTK and WebKit development packages (see the
# README). Without them, vet and test leave it out.
PKGS := ./cmd/recover ./cmd/labsetup ./cmd/webapp ./internal/... ./frontend/... \
	$(shell pkg-config --exists gtk4 webkitgtk-6.0 2>/dev/null && echo ./cmd/files-recovery)
VERSION := 1.0.0

all: build

build:
	go build -o recover ./cmd/recover
	go build -o labsetup ./cmd/labsetup

vet:
	go vet $(PKGS)

test:
	go test -race $(PKGS)

# The desktop app. "production" leaves out the developer tools of the window.
app:
	go build -tags production -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/files-recovery ./cmd/files-recovery

# The developer web server for the same user interface (MASTER_PROMPT section 14). The web files are embedded,
# so rebuild after changing anything in frontend/.
web:
	go build -o webapp ./cmd/webapp

# Serves http://127.0.0.1:8080 and creates disk/web.img on first start.
serve: web
	./webapp

fmt:
	gofmt -w cmd internal frontend

# Build the 100 MB virtual disk, fill it, and delete a subset.
lab:
	bash scripts/setup_lab.sh

# Convenience recovery targets (run `make lab` first).
recover-photos: build
	./recover --image disk/lab.img --want "my photos" --out recovered

recover-pdf: build
	./recover --image disk/lab.img --want "pdf and documents" --out recovered

recover-all: build
	./recover --image disk/lab.img --want everything --out recovered --json recovered/evidence.json

clean:
	rm -f recover labsetup webapp bin/files-recovery
	rm -rf recovered disk/lab.img disk/sample_files
