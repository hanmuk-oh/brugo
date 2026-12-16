// Package xmlfmt reindents XML for reading. Nothing but the whitespace between tags changes:
// attributes, entities, CDATA, comments and namespace prefixes stay as the server wrote them.
package xmlfmt

import (
	"encoding/xml"
	"io"
	"strings"
)

// Over this size a body is shown as it came.
const maxSize = 8 << 20

type node struct {
	elem       bool
	raw        string  // a leaf as written, or an element's start tag
	kids       []*node // of an element
	end        string  // an element's end tag, "" for <a/>
	start, fin int     // where the element lies in the source
}

// Pretty indents s two spaces a level. ok is false when s is not well-formed XML (HTML
// included), and s is then to be shown as it is.
func Pretty(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) == 0 || len(s) > maxSize || s[0] != '<' {
		return s, false
	}
	if head := strings.ToLower(s[:min(len(s), 20)]); strings.HasPrefix(head, "<!doctype html") {
		return s, false
	}
	d := xml.NewDecoder(strings.NewReader(s))
	d.Strict = true
	var top []*node
	var stack []*node
	add := func(n *node) {
		if len(stack) == 0 {
			top = append(top, n)
			return
		}
		p := stack[len(stack)-1]
		p.kids = append(p.kids, n)
	}
	prev := 0
	for {
		tok, err := d.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return s, false
		}
		at := int(d.InputOffset())
		raw := s[prev:at]
		switch tok.(type) {
		case xml.StartElement:
			n := &node{elem: true, raw: raw, start: prev}
			add(n)
			if strings.HasSuffix(raw, "/>") {
				n.fin = at
				// RawToken follows <a/> with its end element, of no width.
				if end, err := d.RawToken(); err != nil || func() bool { _, ok := end.(xml.EndElement); return !ok }() {
					return s, false
				}
			} else {
				stack = append(stack, n)
			}
		case xml.EndElement:
			if len(stack) == 0 {
				return s, false
			}
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			n.end, n.fin = raw, at
		case xml.CharData:
			if strings.TrimSpace(raw) == "" && !strings.HasPrefix(raw, "<![CDATA[") {
				break
			}
			if len(stack) == 0 && !strings.HasPrefix(raw, "<![CDATA[") {
				return s, false // text outside the root: not a document
			}
			add(&node{raw: raw})
		default: // comment, processing instruction, directive
			add(&node{raw: raw})
		}
		prev = at
	}
	if len(stack) != 0 || len(top) == 0 {
		return s, false
	}
	var b strings.Builder
	for i, n := range top {
		if i > 0 {
			b.WriteByte('\n')
		}
		n.write(&b, s, 0)
	}
	return b.String(), true
}

func (n *node) write(b *strings.Builder, src string, depth int) {
	pad := strings.Repeat("  ", depth)
	b.WriteString(pad)
	if !n.elem {
		b.WriteString(strings.TrimSpace(n.raw))
		return
	}
	texts := 0
	for _, k := range n.kids {
		if _, isText := textOnly(k); isText {
			texts++
		}
	}
	switch {
	case n.end == "": // <a/>
		b.WriteString(n.raw)
	case len(n.kids) == 0:
		b.WriteString(n.raw + n.end)
	case strings.Contains(n.raw, `xml:space="preserve"`) || (texts > 0 && !allLeaf(n)):
		b.WriteString(src[n.start:n.fin]) // the whitespace here means something
	case allLeaf(n):
		b.WriteString(n.raw)
		for _, k := range n.kids {
			b.WriteString(k.raw)
		}
		b.WriteString(n.end)
	default:
		b.WriteString(n.raw)
		for _, k := range n.kids {
			b.WriteByte('\n')
			k.write(b, src, depth+1)
		}
		b.WriteByte('\n')
		b.WriteString(pad + n.end)
	}
}

// textOnly reports whether n is character data, CDATA included, and not a comment or the like.
func textOnly(n *node) (string, bool) {
	if n.elem || strings.HasPrefix(n.raw, "<!--") || strings.HasPrefix(n.raw, "<?") || strings.HasPrefix(n.raw, "<!") && !strings.HasPrefix(n.raw, "<![CDATA[") {
		return "", false
	}
	return n.raw, true
}

// allLeaf: the element holds only text, which is then kept on one line with its tags.
func allLeaf(n *node) bool {
	for _, k := range n.kids {
		if _, ok := textOnly(k); !ok {
			return false
		}
	}
	return true
}
