package format

import (
	"regexp"
	"strings"
)

// The dotenv package's line pattern.
var envLine = regexp.MustCompile("(?m)^\\s*(?:export\\s+)?([\\w.-]+)(?:\\s*=\\s*?|:\\s+?)(\\s*'(?:\\\\'|[^'])*'|\\s*\"(?:\\\\\"|[^\"])*\"|\\s*`(?:\\\\`|[^`])*`|[^#\\r\\n]+)?\\s*(?:#.*)?$")

// ParseDotEnv reads a .env file as Bruno does.
func ParseDotEnv(b []byte) map[string]string {
	out := map[string]string{}
	s := strings.ReplaceAll(strings.ReplaceAll(string(b), "\r\n", "\n"), "\r", "\n")
	for _, m := range envLine.FindAllStringSubmatch(s, -1) {
		v := strings.TrimSpace(m[2])
		if len(v) > 1 && strings.IndexByte("'\"`", v[0]) >= 0 && v[len(v)-1] == v[0] {
			double := v[0] == '"'
			v = v[1 : len(v)-1]
			if double {
				v = strings.ReplaceAll(strings.ReplaceAll(v, `\n`, "\n"), `\r`, "\r")
			}
		}
		out[m[1]] = v
	}
	return out
}
