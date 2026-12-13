package ui

import (
	"strings"
	"unicode/utf8"
)

// maxLineBytes is where a line of a large body is broken: shaping a minified document as one
// line takes hundreds of times its size.
const maxLineBytes = 1 << 10

// textLines is a text cut into lines: the text, and where each line starts. That is four bytes
// a line where a slice of strings takes sixteen, which tells on a body of a million lines.
type textLines struct {
	text   string
	starts []uint32 // of each line, then where one after the last would start
}

// wholeText is s as one line, for a text shown whole.
func wholeText(s string) textLines { return textLines{s, []uint32{0, uint32(len(s) + 1)}} }

// splitChunked cuts s into lines and breaks the long ones.
func splitChunked(s string) textLines {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return textLines{}
	}
	walk := func(start func(int)) {
		for at := 0; at <= len(s); {
			end := len(s)
			if i := strings.IndexByte(s[at:], '\n'); i >= 0 {
				end = at + i
			}
			for end-at > maxLineBytes {
				start(at)
				n := maxLineBytes
				for n > 0 && !utf8.RuneStart(s[at+n]) {
					n--
				}
				if n == 0 {
					n = maxLineBytes
				}
				at += n
			}
			start(at)
			at = end + 1
		}
	}
	n := 1
	walk(func(int) { n++ })
	starts := make([]uint32, 0, n) // counted first, so nothing is grown and copied
	walk(func(at int) { starts = append(starts, uint32(at)) })
	return textLines{s, append(starts, uint32(len(s)+1))}
}

func (l textLines) len() int { return max(len(l.starts)-1, 0) }

// carries reports whether line i goes on in the next one, having been broken for its length.
func (l textLines) carries(i int) bool { return i+1 < l.len() && l.text[l.starts[i+1]-1] != '\n' }

// end is where line i ends in the text, its newline left out.
func (l textLines) end(i int) int {
	if l.carries(i) {
		return int(l.starts[i+1])
	}
	return int(l.starts[i+1]) - 1
}

func (l textLines) at(i int) string { return l.text[l.starts[i]:l.end(i)] }
