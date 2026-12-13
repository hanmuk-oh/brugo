package report

import (
	"regexp"
	"slices"
	"strings"

	"github.com/hanmuk-oh/brugo/internal/gitdiff"
)

const minSecret = 4 // shorter values would blot out ordinary text

var (
	jwtRE      = regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*`)
	bearerRE   = regexp.MustCompile(`Bearer [A-Za-z0-9._~+/=-]{8,}`)
	userInfoRE = regexp.MustCompile(`(://)[^/?#\s"'<>]*@`)
	jsonRE     = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"(\s*:\s*)("(?:[^"\\]|\\.)*"|-?[0-9][0-9.eE+-]*)`)
	formRE     = regexp.MustCompile(`(^|[?&])([A-Za-z0-9_.%\[\]-]+)=([^&#\s"']+)`)
	xmlRE      = regexp.MustCompile(`<([A-Za-z_][\w:.-]*)((?:\s[^<>]*)?)>([^<]+)</`)
)

// Secrets picks what is to be blotted out from the engine's "completions" reply: what is
// declared secret, what is named like one, and what .env holds that isn't an address.
func Secrets(completions map[string]any) []string {
	var out []string
	list, _ := completions["variables"].([]any)
	for _, item := range list {
		v, _ := item.(map[string]any)
		name, _ := v["name"].(string)
		value, _ := v["value"].(string)
		secret, _ := v["secret"].(bool)
		if v["source"] == ".env" && !strings.Contains(value, "://") {
			secret = true
		}
		if value != "" && (secret || gitdiff.SecretName(name)) {
			out = append(out, value)
		}
	}
	return out
}

// masker blots secrets out of everything the report shows.
type masker struct{ known *strings.Replacer }

func newMasker(secrets []string) masker {
	s := slices.DeleteFunc(slices.Clone(secrets), func(v string) bool { return len(v) < minSecret })
	slices.SortFunc(s, func(a, b string) int { return len(b) - len(a) }) // a secret may hold another
	var pairs []string
	for _, v := range s {
		pairs = append(pairs, v, gitdiff.Masked)
	}
	return masker{strings.NewReplacer(pairs...)}
}

// Mask blots out of a text the values in secrets and whatever looks like a credential.
func Mask(secrets []string) func(string) string { return newMasker(secrets).text }

// text masks known values and whatever looks like a credential where it stands.
func (m masker) text(s string) string {
	if s == "" {
		return s
	}
	s = m.known.Replace(s)
	s = jwtRE.ReplaceAllString(s, gitdiff.Masked)
	s = bearerRE.ReplaceAllString(s, "Bearer "+gitdiff.Masked)
	s = userInfoRE.ReplaceAllString(s, "${1}"+gitdiff.Masked+"@")
	named := func(re *regexp.Regexp, name int, with func(g []string) string) {
		s = re.ReplaceAllStringFunc(s, func(found string) string {
			if g := re.FindStringSubmatch(found); gitdiff.SecretName(g[name]) {
				return with(g)
			}
			return found
		})
	}
	named(jsonRE, 1, func(g []string) string { return `"` + g[1] + `"` + g[2] + `"` + gitdiff.Masked + `"` })
	named(formRE, 2, func(g []string) string { return g[1] + g[2] + "=" + gitdiff.Masked })
	named(xmlRE, 1, func(g []string) string { return "<" + g[1] + g[2] + ">" + gitdiff.Masked + "</" })
	return s
}

func (m masker) header(name, value string) string {
	if gitdiff.SecretName(name) {
		return gitdiff.Masked
	}
	return m.text(value)
}
