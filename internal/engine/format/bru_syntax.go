package format

// The block syntax of .bru files, following the grammars in Bruno's lang/v2.

import (
	"errors"
	"fmt"
	"strings"
)

type annotation = M // name, value?

type pair struct {
	key, value  string
	list        []any // set for a [ ] value
	annotations []any
}

type scanner struct {
	s string
	i int
}

func newScanner(s string) *scanner {
	return &scanner{s: strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")}
}

func (p *scanner) rest() string { return p.s[p.i:] }
func (p *scanner) end() bool    { return p.i >= len(p.s) }

func (p *scanner) skip(set string) {
	for !p.end() && strings.IndexByte(set, p.s[p.i]) >= 0 {
		p.i++
	}
}

func (p *scanner) eat(prefix string) bool {
	if strings.HasPrefix(p.rest(), prefix) {
		p.i += len(prefix)
		return true
	}
	return false
}

func (p *scanner) line() string {
	n := strings.IndexByte(p.rest(), '\n')
	if n < 0 {
		n = len(p.rest())
	}
	l := p.rest()[:n]
	p.i += n
	return l
}

func (p *scanner) fail(what string) error {
	return fmt.Errorf("format: line %d: %s", 1+strings.Count(p.s[:p.i], "\n"), what)
}

// header reads a block's name, up to its opening bracket.
func (p *scanner) header() string {
	n := strings.IndexAny(p.rest(), "{[\n")
	if n < 0 {
		n = len(p.rest())
	}
	h := strings.TrimSpace(p.rest()[:n])
	p.i += n
	return h
}

// textBlock reads "{ ... }" closed by a brace at the start of a line, returning the lines as
// they are.
func (p *scanner) textBlock() (string, error) {
	if !p.eat("{") {
		return "", p.fail("expected {")
	}
	p.skip("\n")
	if p.eat("}") {
		return "", nil
	}
	n := strings.Index(p.rest(), "\n}")
	if n < 0 {
		return "", p.fail("unclosed block")
	}
	text := p.rest()[:n]
	p.i += n + 2
	return text, nil
}

func outdent(s string, n int) string {
	prefix := strings.Repeat(" ", n)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimPrefix(l, prefix)
	}
	return strings.Join(lines, "\n")
}

func drop(line string, n int) string {
	if len(line) < n {
		return ""
	}
	return line[n:]
}

// multiline reads a ”' value, or returns false leaving the scanner where it was.
func (p *scanner) multiline() (string, bool) {
	if !strings.HasPrefix(p.rest(), "'''") {
		return "", false
	}
	n := strings.Index(p.rest()[3:], "'''")
	if n < 0 {
		return "", false
	}
	lines := strings.Split(p.rest()[3:3+n], "\n")
	for i := range lines {
		lines[i] = drop(lines[i], 4)
	}
	start := p.i
	p.i += n + 6
	out := strings.Join(lines, "\n")
	p.skip(" \t")
	if strings.HasPrefix(p.rest(), "@contentType(") {
		if m := strings.IndexByte(p.rest(), ')'); m >= 0 {
			out += " " + p.rest()[:m+1]
			p.i += m + 1
		}
	}
	p.skip(" \t")
	if !p.end() && p.s[p.i] != '\n' {
		p.i = start
		return "", false
	}
	return strings.TrimSpace(out), true
}

// annotation reads one @name or @name(arg) that stands on its own line.
func (p *scanner) annotation() (annotation, bool) {
	start := p.i
	if !p.eat("@") {
		return nil, false
	}
	n := strings.IndexAny(p.rest(), "() \t\n:")
	if n <= 0 {
		p.i = start
		return nil, false
	}
	a := annotation{"name": p.rest()[:n]}
	p.i += n
	if p.eat("(") {
		v, ok := p.annotationArg()
		if !ok {
			p.i = start
			return nil, false
		}
		a["value"] = v
	}
	p.skip(" \t")
	if !p.eat("\n") {
		p.i = start
		return nil, false
	}
	return a, true
}

func (p *scanner) annotationArg() (string, bool) {
	closed := func(v string, n int) (string, bool) {
		p.i += n
		return v, p.eat(")")
	}
	r := p.rest()
	switch {
	case strings.HasPrefix(r, "'''"):
		if n := strings.Index(r[3:], "'''"); n >= 0 {
			return closed(annotationBlock(r[3:3+n]), n+6)
		}
	case strings.HasPrefix(r, "'"):
		if n := strings.IndexByte(r[1:], '\''); n >= 0 {
			return closed(r[1:1+n], n+2)
		}
	case strings.HasPrefix(r, `"`):
		for n := 1; n < len(r); n++ {
			if r[n] == '\\' {
				n++
			} else if r[n] == '"' {
				return closed(unescape(r[1:n]), n+1)
			}
		}
	default:
		if n := strings.IndexByte(r, ')'); n >= 0 {
			return closed(r[:n], n)
		}
	}
	return "", false
}

var unescaper = strings.NewReplacer(`\r`, "\r", `\n`, "\n", `\t`, "\t", `\"`, `"`, `\\`, `\`)

func unescape(s string) string { return unescaper.Replace(s) }

func indentOf(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }

func annotationBlock(s string) string {
	if !strings.Contains(s, "\n") {
		return s
	}
	lines := strings.Split(s, "\n")
	if lines[0] == "" {
		lines = lines[1:]
	}
	if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	min := -1
	for _, l := range lines {
		if strings.TrimSpace(l) != "" && (min < 0 || indentOf(l) < min) {
			min = indentOf(l)
		}
	}
	for i, l := range lines {
		if strings.TrimSpace(l) == "" {
			lines[i] = ""
		} else {
			lines[i] = l[min:]
		}
	}
	return strings.Join(lines, "\n")
}

// dictionary reads "{ key: value ... }". In an assert block keys may hold spaces.
func (p *scanner) dictionary() ([]pair, error) {
	p.skip(" \t")
	if !p.eat("{") {
		return nil, p.fail("expected {")
	}
	var out []pair
	for {
		if p.eat("\n}") {
			return out, nil
		}
		if p.end() {
			return nil, p.fail("unclosed block")
		}
		if strings.IndexByte(" \t\n", p.s[p.i]) >= 0 {
			p.i++
			continue
		}
		var pr pair
		for {
			a, ok := p.annotation()
			if !ok {
				break
			}
			pr.annotations = append(pr.annotations, a)
			p.skip(" \t")
		}
		if err := p.key(&pr); err != nil {
			return nil, err
		}
		p.skip(" \t")
		if v, ok := p.multiline(); ok {
			pr.value = v
		} else if l, ok := p.list(); ok {
			pr.list = l
		} else {
			pr.value = strings.TrimSpace(p.line())
		}
		out = append(out, pr)
	}
}

func (p *scanner) key(pr *pair) error {
	start := p.i
	prefix := ""
	if p.eat("~") {
		prefix = "~"
	}
	if p.eat(`"`) {
		var b strings.Builder
		for !p.end() && p.s[p.i] != '\n' {
			if p.eat(`\"`) {
				b.WriteByte('"')
				continue
			}
			if p.eat(`"`) {
				p.skip(" \t")
				if p.eat(":") {
					pr.key = prefix + b.String()
					return nil
				}
				break
			}
			b.WriteByte(p.s[p.i])
			p.i++
		}
	}
	p.i = start
	n := strings.IndexAny(p.rest(), ":\n")
	if n < 0 || p.s[p.i+n] != ':' {
		return p.fail("expected key: value")
	}
	pr.key = strings.TrimSpace(p.rest()[:n])
	p.i += n + 1
	return nil
}

// list reads a [ ] value spread over lines.
func (p *scanner) list() ([]any, bool) {
	r := p.rest()
	if !strings.HasPrefix(r, "[") || !strings.HasPrefix(strings.TrimLeft(r[1:], " \t"), "\n") {
		return nil, false
	}
	start := p.i
	p.line()
	items := []any{}
	for p.eat("\n") {
		switch l := strings.TrimSpace(p.line()); l {
		case "]":
			return items, true
		case "}":
			p.i = start
			return nil, false
		case "":
		default:
			items = append(items, l)
		}
	}
	p.i = start
	return nil, false
}

// array reads "[ a, b ]" whose entries may carry annotations.
func (p *scanner) array(quoted bool) ([]pair, error) {
	p.skip(" \t")
	if !p.eat("[") {
		return nil, p.fail("expected [")
	}
	var out []pair
	for {
		p.skip(" \t\n")
		var pr pair
		for {
			a, ok := p.annotation()
			if !ok {
				break
			}
			pr.annotations = append(pr.annotations, a)
			p.skip(" \t\n")
		}
		if quoted && p.eat(`"`) {
			n := 0
			for r := p.rest(); n < len(r) && r[n] != '"'; n++ {
				if r[n] == '\\' {
					n++
				}
			}
			if n >= len(p.rest()) {
				return nil, p.fail("unclosed quote")
			}
			pr.key = unescape(p.rest()[:n])
			p.i += n + 1
		} else {
			n := strings.IndexAny(p.rest(), ",[]\n")
			if n < 0 {
				return nil, p.fail("unclosed [")
			}
			pr.key = strings.TrimSpace(p.rest()[:n])
			p.i += n
		}
		out = append(out, pr)
		p.skip(" \t\n")
		if p.eat("]") {
			return out, nil
		}
		if !p.eat(",") {
			return nil, errors.New("format: expected , or ] in list")
		}
	}
}
