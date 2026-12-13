module brugo

go 1.26.0

require (
	charm.land/bubbles/v2 v2.2.2
	charm.land/bubbletea/v2 v2.3.0
	charm.land/lipgloss/v2 v2.1.1
	gioui.org v0.10.3
	github.com/andybalholm/brotli v1.2.0
	github.com/charmbracelet/x/ansi v0.12.0
	github.com/coder/websocket v1.8.16
	github.com/dop251/goja v0.0.0-20261211211448-69b1258aead8
	github.com/go-text/typesetting v0.3.6-0.20261025142056-be47f20d0c71
	github.com/klauspost/compress v1.20.3
	github.com/lrstanley/bubblezone/v2 v2.0.1
	github.com/mattn/go-runewidth v0.0.31
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.2
	golang.org/x/image v0.41.0
	golang.org/x/net v0.48.0
	golang.org/x/sys v0.49.0
	gopkg.in/yaml.v3 v3.0.1
	software.sslmate.com/src/go-pkcs12 v0.7.3
)

require (
	gioui.org/shader v1.0.9 // indirect
	github.com/atotto/clipboard v0.1.4 // indirect
	github.com/bits-and-blooms/bitset v1.24.6 // indirect
	github.com/charmbracelet/colorprofile v0.4.3 // indirect
	github.com/charmbracelet/ultraviolet v0.0.0-20261204153200-39a299002c94 // indirect
	github.com/charmbracelet/x/term v0.2.2 // indirect
	github.com/charmbracelet/x/termios v0.1.1 // indirect
	github.com/charmbracelet/x/windows v0.2.2 // indirect
	github.com/clipperhouse/displaywidth v0.11.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/dlclark/regexp2/v2 v2.11.0 // indirect
	github.com/go-sourcemap/sourcemap v2.1.3+incompatible // indirect
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	github.com/google/pprof v0.0.0-20230207041349-798e818bf904 // indirect
	github.com/lucasb-eyer/go-colorful v1.4.1 // indirect
	github.com/muesli/cancelreader v0.2.2 // indirect
	github.com/rivo/uniseg v0.4.8-0.20261110175422-3a370411ca06 // indirect
	github.com/xo/terminfo v1.3.1 // indirect
	golang.org/x/crypto v0.46.0 // indirect
	golang.org/x/exp/shiny v0.0.0-20250408133849-7e4ce0ab07d0 // indirect
	golang.org/x/sync v0.24.0 // indirect
	golang.org/x/text v0.43.0 // indirect
)

// go-text at upstream PR #320 (commit de58a83, unmerged): glyf glyphs parsed on demand, on top
// of main with PR #299 (fonts used in place). Only non-test sources, plus brugo_glyf_test.go.
// Drop this once a go-text release has both.
replace github.com/go-text/typesetting => ./third_party/typesetting
