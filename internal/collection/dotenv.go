package collection

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The line format of the dotenv package bru reads .env with. The value is matched so that
// lines inside a quoted multi-line one are not taken for names, and then dropped.
var dotEnvLine = regexp.MustCompile("(?m)^\\s*(?:export\\s+)?([\\w.-]+)(?:\\s*=\\s*?|:\\s+?)" +
	"(\\s*'(?:\\\\'|[^'])*'|\\s*\"(?:\\\\\"|[^\"])*\"|\\s*`(?:\\\\`|[^`])*`|[^#\\r\\n]+)?\\s*(?:#.*)?$")

// DotEnvKeys lists the names, and only the names, defined by the collection's .env file.
func DotEnvKeys(root string) []string {
	b, err := os.ReadFile(filepath.Join(root, ".env"))
	if err != nil {
		return nil
	}
	var out []string
	for _, m := range dotEnvLine.FindAllStringSubmatch(strings.ReplaceAll(string(b), "\r\n", "\n"), -1) {
		out = append(out, strings.Clone(m[1]))
	}
	slices.Sort(out)
	return slices.Compact(out)
}
