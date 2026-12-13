package script

import (
	"embed"
	"sync"

	"github.com/dop251/goja"
)

// The libraries scripts can require, minified, each with its license beside it.
//
//go:embed lib prelude.js
var files embed.FS

var libFiles = map[string]string{
	"chai":      "lib/chai.min.js",      // 4.5.0, the version Bruno ships
	"lodash":    "lib/lodash.min.js",    // 4.18.1
	"crypto-js": "lib/crypto-js.min.js", // 4.2.0
	"moment":    "lib/moment.min.js",    // 2.31.0
	"uuid":      "lib/uuid.min.js",      // 10.0.0
}

var (
	programMu sync.Mutex
	programs  = map[string]*goja.Program{}
)

// program compiles a source once, on first use; runtimes share the result.
func program(name string) (*goja.Program, error) {
	programMu.Lock()
	defer programMu.Unlock()
	if p := programs[name]; p != nil {
		return p, nil
	}
	path, wrap := "prelude.js", false
	if name != "prelude" {
		path, wrap = libFiles[name], true
	}
	src, err := files.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := string(src)
	if wrap { // as a CommonJS module
		text = "(function (module, exports) {\n" + text + "\n})"
	}
	p, err := goja.Compile(path, text, false)
	if err != nil {
		return nil, err
	}
	programs[name] = p
	return p, nil
}
