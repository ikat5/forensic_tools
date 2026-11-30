# Recovery Lab - Makefile
#
# Note: builds are scoped to ./cmd/... and ./internal/... on purpose. The lab
# generates a realistic sample source file (server.go) inside disk/sample_files,
# and scoping keeps the Go toolchain from trying to compile that sample as part
# of this module.

.PHONY: all build lab recover-photos recover-pdf recover-all clean vet test fmt web serve

all: build

build:
	go build -o recover ./cmd/recover
	go build -o labsetup ./cmd/labsetup

vet:
	go vet ./cmd/... ./internal/...

test:
	go test -race ./cmd/... ./internal/...

# The Files web app (MASTER_PROMPT section 14). The web files are embedded,
# so rebuild after changing anything in cmd/webapp/web/.
web:
	go build -o webapp ./cmd/webapp

# Serves http://127.0.0.1:8080 and creates disk/web.img on first start.
serve: web
	./webapp

fmt:
	gofmt -w cmd internal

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
	rm -f recover labsetup webapp
	rm -rf recovered disk/lab.img disk/sample_files
