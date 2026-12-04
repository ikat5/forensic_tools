# Recovery Lab - Makefile
#
# Note: builds are scoped to ./cmd/... and ./internal/... on purpose. The lab
# generates a realistic sample source file (server.go) inside disk/sample_files,
# and scoping keeps the Go toolchain from trying to compile that sample as part
# of this module.

.PHONY: all build lab recover-photos recover-pdf recover-all clean vet test fmt web serve app launcher deb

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

# The Debian package, for Ubuntu 22.04 and newer and what is based on it. It uses GTK 3 and WebKitGTK 4.1, not GTK 4 like
# "make app": see docs/NOTES.md, section 17. Build it on Ubuntu 22.04: a newer system makes a program that 22.04 cannot start.
# Made by the packager of Wails at the version in go.mod.
# files-recovery.png is files-recovery.svg at 256 px: render it again if the drawing changes.
GOARCH := $(shell go env GOARCH)
DEB := bin/files-recovery_$(VERSION)_$(GOARCH).deb
deb:
	go build -tags production,gtk3 -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/deb/files-recovery ./cmd/files-recovery
	@! objdump -T bin/deb/files-recovery | grep -E 'GLIBC_2\.(3[6-9]|[4-9][0-9])' || { echo "This needs a newer libc than Ubuntu 22.04 has. Build it on 22.04."; exit 1; }
	VERSION=$(VERSION) GOARCH=$(GOARCH) go run -tags gtk3 github.com/wailsapp/wails/v3/cmd/wails3@$(shell go list -m -f '{{.Version}}' github.com/wailsapp/wails/v3) \
		tool package -format deb -name files-recovery -config build/linux/nfpm.yaml -out bin
	mv bin/files-recovery.deb $(DEB)
	@echo "Install it with: sudo apt install ./$(DEB)"

# Adds bin/files-recovery to this user's app grid. The dock takes the icon of the window from here too.
LAUNCHERS := $(or $(XDG_DATA_HOME),$(HOME)/.local/share)/applications
launcher:
	mkdir -p "$(LAUNCHERS)"
	sed -e 's|^Exec=.*|Exec="$(CURDIR)/bin/files-recovery"|' -e 's|^Icon=.*|Icon=$(CURDIR)/build/linux/files-recovery.svg|' \
		build/linux/files-recovery.desktop > "$(LAUNCHERS)/files-recovery.desktop"
	-update-desktop-database -q "$(LAUNCHERS)"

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
	rm -f recover labsetup webapp bin/files-recovery bin/files-recovery_*.deb
	rm -rf recovered disk/lab.img disk/sample_files
