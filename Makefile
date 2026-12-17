# Wayland-only build: WSLg (and most Linux desktops) provide Wayland, and this avoids needing
# the X11-xcb / Vulkan dev headers. Drop the tags if you have them and want X11 too.
TAGS    := nox11,novulkan
LDFLAGS := -s -w

# Terminal version: no window, no C compiler, one file to copy.
.PHONY: tui
tui:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o brugo-tui ./cmd/brugo-tui

# The terminal version for every platform, in dist/.
# A release sets BRUGO_VERSION to its tag, which `brugo-tui update` compares with.
.PHONY: tui-all
tui-all:
	@for t in linux/amd64 linux/arm64 windows/amd64 darwin/arm64 darwin/amd64; do \
		os=$${t%/*}; arch=$${t#*/}; ext=; [ $$os = windows ] && ext=.exe; \
		echo dist/brugo-tui-$$os-$$arch$$ext; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags="$(LDFLAGS) -X github.com/hanmuk-oh/brugo/internal/update.Version=$(BRUGO_VERSION)" -o dist/brugo-tui-$$os-$$arch$$ext ./cmd/brugo-tui || exit 1; \
	done
	cp LICENSE dist/
	sh tools/notices.sh > dist/THIRD-PARTY-NOTICES.txt

# The Windows desktop app, in dist/.
.PHONY: gui-windows-dist
gui-windows-dist:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -C gui -trimpath -ldflags="$(LDFLAGS) -H=windowsgui -X github.com/hanmuk-oh/brugo/internal/update.Version=$(BRUGO_VERSION)" -o ../dist/brugo-gui-windows-amd64.exe .

# Everything a release carries except the Linux app: the terminal version and the Windows app.
.PHONY: release
release: tui-all gui-windows-dist

# The Linux desktop app. It needs a C compiler and the X11/Wayland/EGL dev packages (the release
# workflow installs them), so it is not part of `release`. Wayland and X11 both; no Vulkan.
.PHONY: gui-linux
gui-linux:
	mkdir -p dist
	CGO_ENABLED=1 go build -C gui -tags novulkan -trimpath -ldflags="$(LDFLAGS) -X github.com/hanmuk-oh/brugo/internal/update.Version=$(BRUGO_VERSION)" -o ../dist/brugo-gui-linux-amd64 .

# Rebuilds the converters built into brugo (needs Node).
.PHONY: converters
converters:
	sh internal/convert/js/build.sh

# Rebuilds the icon resources that go puts into the Windows exes, after assets/app-icon.ico changes.
# Gio takes the window's icon from resource #1.
WINRES := go run github.com/tc-hib/go-winres@v0.3.3 make --in assets/winres.json --arch amd64
.PHONY: icons
icons:
	$(WINRES) --out gui/rsrc
	$(WINRES) --out cmd/brugo-tui/rsrc

# The sample server, on http://127.0.0.1:8080. A module of its own.
.PHONY: sample-server
sample-server:
	go run -C examples/sample-server .

# The GUI (gui/) is a module of its own.
.PHONY: build gui-windows windows run test snapshot clean
build:
	go build -C gui -tags $(TAGS) -trimpath -ldflags="$(LDFLAGS)" -o ../brugo .

# Native Windows binary, cross-compiled (Gio needs no C compiler there).
# `make windows` is the old name.
windows: gui-windows
gui-windows:
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -C gui -trimpath -ldflags="$(LDFLAGS) -H=windowsgui" -o ../brugo.exe .

run: build
	./brugo examples/sample-api

test:
	go vet ./cmd/... ./internal/...
	go test ./cmd/... ./internal/...
	cd examples/sample-server && go vet ./... && go test ./...
	cd gui && go vet -tags $(TAGS) ./... && go test -tags $(TAGS) ./... github.com/go-text/typesetting/font

# Renders the UI offscreen after running the sample collection (mock server must be up).
snapshot: build
	./brugo -snapshot snapshot.png -autorun -select users/get-user.yml examples/sample-api

clean:
	rm -f brugo brugo-tui brugo.exe snapshot.png
