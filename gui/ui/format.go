package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Reformatting of JSON and GraphQL text ("Prettify" and the response's Pretty view).

var varRE = regexp.MustCompile(`"(?:\\.|[^"\\\n])*"|\{\{[^{}\n]*\}\}`)

// prettyJSON reindents s. {{variables}} used as bare values survive.
func prettyJSON(s string) (string, bool) {
	var vars []string
	masked := varRE.ReplaceAllStringFunc(s, func(m string) string {
		if m[0] == '"' {
			return m
		}
		vars = append(vars, m)
		return fmt.Sprintf(`"__brugo_var_%d__"`, len(vars)-1)
	})
	var out bytes.Buffer
	if json.Indent(&out, []byte(strings.TrimSpace(masked)), "", "  ") != nil {
		return s, false
	}
	res := out.String()
	for i, v := range vars {
		res = strings.Replace(res, fmt.Sprintf(`"__brugo_var_%d__"`, i), v, 1)
	}
	return res, true
}

var gqlToken = regexp.MustCompile(`"""[\s\S]*?"""|"(?:\\.|[^"\\\n])*"|#[^\n]*|\{\{[^{}\n]*\}\}|\.\.\.|[$@]?[A-Za-z_][A-Za-z0-9_]*|-?[0-9][0-9.eE+-]*|\S`)

// prettyGraphQL puts one field per line, indented by selection depth.
func prettyGraphQL(src string) string {
	var b strings.Builder
	depth, parens := 0, 0
	prev := ""
	newline := func() {
		b.WriteByte('\n')
		b.WriteString(strings.Repeat("  ", depth))
	}
	isWord := func(t string) bool {
		if t == "" {
			return false
		}
		r := []rune(t)
		return unicode.IsLetter(r[0]) || unicode.IsDigit(r[0]) || strings.ContainsRune(`_$"-`, r[0]) || strings.HasPrefix(t, "{{")
	}
	for _, t := range gqlToken.FindAllString(src, -1) {
		switch {
		case strings.HasPrefix(t, "#"):
			if prev != "" {
				newline()
			}
			b.WriteString(t)
		case parens > 0: // arguments and variable definitions stay on one line
			switch {
			case t == ")":
				parens--
			case t == "(":
				parens++
			}
			if prev == ":" || prev == "," || prev == "=" || t == "=" || (isWord(t) && (isWord(prev) || prev == "!" || prev == "}" || prev == "]")) {
				if prev != "," && (isWord(t) && (isWord(prev) || prev == "!" || prev == "}" || prev == "]")) {
					b.WriteByte(',')
				}
				b.WriteByte(' ')
			}
			b.WriteString(t)
		case t == "(":
			parens++
			b.WriteString(t)
		case t == "{":
			if prev != "" {
				b.WriteByte(' ')
			}
			b.WriteString(t)
			depth++
			newline()
		case t == "}":
			depth = max(depth-1, 0)
			newline()
			b.WriteString(t)
		case t == ",":
			continue
		default:
			switch {
			case prev == "{":
			case prev == "}" && depth == 0:
				b.WriteString("\n\n")
			case strings.HasPrefix(prev, "#"):
				newline()
			case prev == ":" || (t == "..." && depth == 0):
				b.WriteByte(' ')
			case t == ":" || prev == "..." && t != "on":
			case prev == "..." || prev == "on" || t == "on" && depth == 0 || strings.HasPrefix(t, "@"):
				b.WriteByte(' ')
			case depth > 0 && (isWord(t) || t == "...") && (isWord(prev) || prev == ")" || prev == "}"):
				newline()
			case isWord(t) && isWord(prev):
				b.WriteByte(' ')
			}
			b.WriteString(t)
		}
		prev = t
	}
	return b.String()
}
