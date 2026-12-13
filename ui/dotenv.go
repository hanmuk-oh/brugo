package ui

// The .env file as a document: the variables dotenv finds in it, with everything else kept as
// it is, so that editing one in the table leaves the other lines alone.

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"gioui.org/widget"
)

// dotenvLine is the pattern of dotenv 16 (lib/main.js), which bru reads .env with. JavaScript's
// \s and . cover more than Go's.
var dotenvLine = func() *regexp.Regexp {
	const space = `[\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]`
	p := `(?m)^\s*(?:export\s+)?([\w.-]+)(?:\s*=\s*?|:\s+?)` +
		`(\s*'(?:\\'|[^'])*'|\s*"(?:\\"|[^"])*"|\s*` + "`(?:\\\\`|[^`])*`" + `|[^#\r\n]+)?\s*(?:#DOT*)?$`
	p = strings.ReplaceAll(p, `\s`, space)
	return regexp.MustCompile(strings.ReplaceAll(p, "DOT", `[^\n\r\x{2028}\x{2029}]`))
}()

var (
	dotenvName = regexp.MustCompile(`^[\w.-]+$`)
	// A commented-out assignment is shown as a variable that is off.
	dotenvOff = regexp.MustCompile(`^([ \t]*#[ \t]*)((?:export[ \t]+)?[A-Za-z_][\w.-]*=.*)$`)
)

func isJSSpace(r rune) bool { return r == 0xfeff || r != 0x85 && unicode.IsSpace(r) }

// dotVar is one variable as found in the text. The offsets are into its lines, joined by \n.
type dotVar struct {
	key, value         string
	off                string // the comment marker of a variable that is off, "" = on
	first, last        int    // lines
	keyStart, keyEnd   int
	valStart, valEnd   int // the value as written, quotes included
	quote              byte
	quotedOnSeveralLns bool
}

// dotScan finds the variables of src, which has \n line ends, the way dotenv does.
func dotScan(src string) []dotVar {
	var out []dotVar
	for _, m := range dotenvLine.FindAllStringSubmatchIndex(src, -1) {
		v := dotVar{key: src[m[2]:m[3]], keyStart: m[2], keyEnd: m[3]}
		// The match may begin with blank lines; the variable begins at its first word.
		word := m[0] + len(src[m[0]:m[2]]) - len(strings.TrimLeftFunc(src[m[0]:m[2]], isJSSpace))
		start := strings.LastIndexByte(src[:word], '\n') + 1
		// Where the value goes if there is none: right after the separator.
		sep := m[3] + strings.IndexAny(src[m[3]:], "=:") + 1
		v.valStart, v.valEnd = sep, sep
		raw := ""
		if m[4] >= 0 {
			raw = src[m[4]:m[5]]
			if t := strings.TrimFunc(raw, isJSSpace); t != "" {
				v.valStart = m[4] + strings.Index(raw, t)
				v.valEnd = v.valStart + len(t)
				raw = t
			} else {
				raw = ""
			}
		}
		v.value = raw
		if raw != "" {
			q := raw[0]
			if len(raw) > 1 && (q == '"' || q == '\'' || q == '`') && raw[len(raw)-1] == q {
				v.value = raw[1 : len(raw)-1]
				v.quote, v.quotedOnSeveralLns = q, strings.Contains(raw, "\n")
			}
			if q == '"' {
				v.value = strings.ReplaceAll(strings.ReplaceAll(v.value, `\n`, "\n"), `\r`, "\r")
			}
		}
		end := max(v.valEnd, v.keyEnd)
		v.first = strings.Count(src[:start], "\n")
		v.last = v.first + strings.Count(src[start:end], "\n")
		v.keyStart, v.keyEnd, v.valStart, v.valEnd = v.keyStart-start, v.keyEnd-start, v.valStart-start, v.valEnd-start
		out = append(out, v)
	}
	return out
}

// dotOffLine reads a commented-out line. Prose that merely contains "NAME=" is left alone: the
// value has to be quoted or a single word.
func dotOffLine(line string) (dotVar, bool) {
	m := dotenvOff.FindStringSubmatch(line)
	if m == nil {
		return dotVar{}, false
	}
	found := dotScan(m[2])
	if len(found) != 1 {
		return dotVar{}, false
	}
	v := found[0]
	if v.quote == 0 && strings.IndexFunc(m[2][v.valStart:v.valEnd], isJSSpace) >= 0 {
		return dotVar{}, false
	}
	v.off = m[1]
	return v, true
}

type dotLine struct{ text, end string }

func dotLines(src string) []dotLine {
	var out []dotLine
	for src != "" {
		i := strings.IndexAny(src, "\r\n")
		if i < 0 {
			return append(out, dotLine{text: src})
		}
		n := 1
		if strings.HasPrefix(src[i:], "\r\n") {
			n = 2
		}
		out = append(out, dotLine{src[:i], src[i : i+n]})
		src = src[i+n:]
	}
	return out
}

// dotItem is a run of lines: one variable, or one line of anything else.
type dotItem struct {
	text, end string // text keeps the line ends inside it, end is the one after it
	row       *dotRow
}

type dotRow struct {
	key, val widget.Editor
	on       widget.Bool
	del      widget.Clickable

	at           dotVar // as found in the item's text
	key0, val0   string // the editors as loaded
	added, blank bool
}

func (r *dotRow) edited() bool {
	return r.added || r.key.Text() != r.key0 || r.val.Text() != r.val0 || r.on.Value != (r.at.off == "")
}

// rebase takes the editors as they are for what is in the item.
func (r *dotRow) rebase(at dotVar) {
	r.at, r.added = at, false
	r.key0, r.val0 = r.key.Text(), r.val.Text()
}

func newDotRow(at dotVar) *dotRow {
	r := &dotRow{at: at}
	r.key.SingleLine = true
	r.key.SetText(at.key)
	// A single-line editor would turn newlines into spaces.
	r.val.SingleLine = !strings.ContainsAny(at.value, "\r\n")
	r.val.SetText(at.value)
	r.on.Value = at.off == ""
	r.key0, r.val0 = r.key.Text(), r.val.Text()
	return r
}

type dotDoc struct {
	items []*dotItem
	eol   string // for new lines
}

// dotSplit cuts src into its variables and the lines between them.
func dotSplit(src string, each func(text, end string, v *dotVar)) {
	lines := dotLines(src)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = l.text
	}
	vars := dotScan(strings.Join(texts, "\n"))
	for i := 0; i < len(lines); i++ {
		text, end := lines[i].text, lines[i].end
		var v *dotVar
		if len(vars) > 0 && vars[0].first == i {
			for ; i < vars[0].last; i++ {
				text += end + lines[i+1].text
				end = lines[i+1].end
			}
			v, vars = &vars[0], vars[1:]
		} else if off, ok := dotOffLine(text); ok {
			v = &off
		}
		each(text, end, v)
	}
}

func parseDot(src string) *dotDoc {
	d := &dotDoc{eol: "\n"}
	if strings.Contains(src, "\r\n") {
		d.eol = "\r\n"
	}
	dotSplit(src, func(text, end string, v *dotVar) {
		it := &dotItem{text: text, end: end}
		if v != nil {
			it.row = newDotRow(*v)
		}
		d.items = append(d.items, it)
	})
	return d
}

func (d *dotDoc) add() *dotRow {
	r := newDotRow(dotVar{})
	r.added = true
	d.items = append(d.items, &dotItem{row: r})
	return r
}

func (d *dotDoc) remove(r *dotRow) {
	i := slices.IndexFunc(d.items, func(it *dotItem) bool { return it.row == r })
	if i < 0 {
		return
	}
	// A file without a final newline keeps being one.
	if i == len(d.items)-1 && i > 0 && d.items[i].end == "" && !r.added {
		d.items[i-1].end = ""
	}
	d.items = slices.Delete(slices.Clone(d.items), i, i+1)
}

func (d *dotDoc) rows() []*dotRow {
	var out []*dotRow
	for _, it := range d.items {
		if it.row != nil {
			out = append(out, it.row)
		}
	}
	return out
}

// state is what the rows hold, for noticing changes.
func (d *dotDoc) state() string {
	var b strings.Builder
	for _, r := range d.rows() {
		fmt.Fprintf(&b, "%p %q %q %v\n", r, r.key.Text(), r.val.Text(), r.on.Value)
	}
	return b.String()
}

type dotPair struct {
	key, value string
	on         bool
}

func dotPairs(src string) []dotPair {
	var out []dotPair
	dotSplit(src, func(_, _ string, v *dotVar) {
		if v != nil {
			out = append(out, dotPair{v.key, v.value, v.off == ""})
		}
	})
	return out
}

// dotOutput is the file the rows make.
type dotOutput struct {
	text  string
	items []*dotItem // those written
}

// render writes the rows back. Untouched lines are copied; a changed value keeps its line's
// "export", spacing, comment and, if it can, quoting. The result is read back, so that what bru
// will see is what the table shows.
func (d *dotDoc) render() (dotOutput, error) {
	var items []*dotItem
	var texts []string
	var want []dotPair
	for _, it := range d.items {
		r := it.row
		if r != nil && r.added {
			name := strings.TrimSpace(r.key.Text())
			if name == "" && r.val.Text() == "" {
				continue
			}
		}
		items = append(items, it)
		texts = append(texts, it.text)
		if r != nil && !r.added {
			want = append(want, dotPair{r.at.key, r.at.value, r.at.off == ""})
		}
	}
	join := func() string {
		var b strings.Builder
		for i, it := range items {
			if texts[i] == "" && it.row != nil && it.row.added {
				continue // not written yet
			}
			end := it.end
			if it.row != nil && it.row.added {
				if s := b.String(); s != "" && !strings.HasSuffix(s, "\n") && !strings.HasSuffix(s, "\r") {
					b.WriteString(d.eol)
					end = "" // the file had no final newline
				} else {
					end = d.eol
				}
			}
			b.WriteString(texts[i])
			b.WriteString(end)
		}
		return b.String()
	}
	n := 0 // rows before this one
	for i, it := range items {
		r := it.row
		if r == nil {
			continue
		}
		if !r.edited() {
			n++
			continue
		}
		name := r.key.Text()
		if name != r.key0 || r.added {
			name = strings.TrimSpace(name)
		}
		value := r.val.Text()
		if value == r.val0 && !r.added {
			value = r.at.value // the editor may hold it differently
		}
		switch {
		case name == "":
			return dotOutput{}, errors.New("every variable needs a name")
		case !dotenvName.MatchString(name):
			return dotOutput{}, fmt.Errorf("%q can't be a name in .env: use letters, digits, _ . and -", name)
		}
		p := dotPair{name, value, r.on.Value}
		if r.added {
			want = slices.Insert(want, n, p)
		} else {
			want[n] = p
		}
		ok := false
		for _, text := range r.spellings(it.text, name, value) {
			texts[i] = strings.ReplaceAll(text, "\n", d.eol)
			if slices.Equal(dotPairs(join()), want) {
				ok = true
				break
			}
		}
		if !ok {
			return dotOutput{}, fmt.Errorf("%s can't be written so that bru reads this value back; try the Raw view", name)
		}
		n++
	}
	out := dotOutput{text: join(), items: items}
	if !slices.Equal(dotPairs(out.text), want) {
		return dotOutput{}, errors.New("this change would alter how other lines are read; make it in the Raw view")
	}
	return out, nil
}

// commit makes the rendered text the document's own, keeping the rows and their editors.
func (d *dotDoc) commit(out dotOutput) {
	var written, blank []*dotRow
	for _, r := range d.rows() {
		if slices.ContainsFunc(out.items, func(it *dotItem) bool { return it.row == r }) {
			written = append(written, r)
		} else {
			blank = append(blank, r)
		}
	}
	next := parseDot(out.text)
	i := 0
	for _, it := range next.items {
		if it.row != nil {
			written[i].rebase(it.row.at)
			it.row = written[i]
			i++
		}
	}
	for _, r := range blank {
		next.items = append(next.items, &dotItem{row: r})
	}
	d.items = next.items
}

// spellings are the ways to write a row, best first.
func (r *dotRow) spellings(text, name, value string) []string {
	at := r.at
	body, ks, ke, vs, ve := name+"=", 0, len(name), len(name)+1, len(name)+1
	if !r.added {
		body = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")[len(at.off):]
		ks, ke, vs, ve = at.keyStart, at.keyEnd, at.valStart, at.valEnd
	}
	head := body[:ks] + name + body[ke:vs]
	off := ""
	if !r.on.Value {
		if off = at.off; off == "" {
			off = "# "
		}
		head = body[:ks] + name + "=" // the only form an off line is recognised in
	} else if strings.HasSuffix(head, ":") {
		head += " "
	}

	var tokens []string
	if !r.added && value == at.value {
		tokens = append(tokens, body[vs:ve])
	}
	old := ""
	if !r.added {
		old = body[vs:ve]
	}
	bare := func() {
		spaced := strings.IndexFunc(value, isJSSpace) >= 0
		wasSpaced := at.quote == 0 && strings.IndexFunc(old, isJSSpace) >= 0
		if value == "" || !strings.ContainsAny(value[:1], "\"'`") && (!spaced || wasSpaced) {
			tokens = append(tokens, value)
		}
	}
	quoted := func(q byte, literal bool) {
		v := value
		if q == '"' && !literal {
			v = strings.ReplaceAll(strings.ReplaceAll(v, "\r", `\r`), "\n", `\n`)
		}
		tokens = append(tokens, string(q)+v+string(q))
	}
	if at.quote != 0 {
		if !strings.Contains(value, string(at.quote)) {
			if at.quotedOnSeveralLns {
				quoted(at.quote, true)
			}
			quoted(at.quote, false)
		}
	} else {
		bare()
	}
	styles := []byte{'\'', '"', '`'}
	if strings.ContainsAny(value, "\r\n") {
		styles = []byte{'"', '\'', '`'}
	}
	for _, q := range styles {
		if !strings.Contains(value, string(q)) {
			quoted(q, false)
			quoted(q, true)
		}
	}
	// Quotes inside quotes: dotenv reads some of these, and the read-back tells which.
	quoted('"', false)
	quoted('\'', false)
	tokens = append(tokens, value)

	var out []string
	for _, t := range tokens {
		s := off + head + t + body[ve:]
		if off != "" && strings.Contains(s, "\n") {
			continue
		}
		out = append(out, s)
	}
	return out
}

// dotSecret says whether a value is masked in the table.
func dotSecret(name, value string) bool {
	n := strings.ToLower(name)
	return secretName(n) || secretValue(value) || strings.HasSuffix(n, "_key") || strings.HasSuffix(n, "_pass") ||
		strings.Contains(value, "://") && strings.Contains(value, "@")
}
