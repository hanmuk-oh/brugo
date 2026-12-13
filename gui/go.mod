module github.com/hanmuk-oh/brugo/gui

go 1.26.0

require (
	gioui.org v0.10.3
	github.com/andybalholm/brotli v1.2.0 // indirect
	github.com/coder/websocket v1.8.16 // indirect
	github.com/dop251/goja v0.0.0-20261211211448-69b1258aead8 // indirect
	github.com/go-text/typesetting v0.3.6-0.20261025142056-be47f20d0c71
	github.com/klauspost/compress v1.20.3 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.2 // indirect
	golang.org/x/image v0.26.0
	golang.org/x/net v0.54.0 // indirect
	golang.org/x/sys v0.49.0
	gopkg.in/yaml.v3 v3.0.1 // indirect
	software.sslmate.com/src/go-pkcs12 v0.7.3 // indirect
)

require (
	gioui.org/shader v1.0.9 // indirect
	github.com/dlclark/regexp2/v2 v2.11.0 // indirect
	github.com/go-sourcemap/sourcemap v2.1.3+incompatible // indirect
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	github.com/google/pprof v0.0.0-20230207041349-798e818bf904 // indirect
	golang.org/x/crypto v0.52.0 // indirect
	golang.org/x/exp/shiny v0.0.0-20250408133849-7e4ce0ab07d0 // indirect
	golang.org/x/text v0.43.0 // indirect
)

// go-text at upstream PR #320 (commit de58a83, unmerged): glyf glyphs parsed on demand, on top
// of main with PR #299 (fonts used in place). Only non-test sources, plus brugo_glyf_test.go.
// Drop this once a go-text release has both.
replace github.com/go-text/typesetting => ../third_party/typesetting

require github.com/hanmuk-oh/brugo v0.0.0

// The GUI is a module of its own so that the replace directives stay out of the main one,
// which `go install` would otherwise refuse.
replace github.com/hanmuk-oh/brugo => ../
