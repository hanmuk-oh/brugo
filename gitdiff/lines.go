// Package gitdiff is what the Git screens of both interfaces work out about a change: the line
// diff of two versions of a file, what changed in a Bruno file field by field, what such a file
// is called, and the masking of secrets. It draws nothing.
package gitdiff

import (
	"slices"
	"strings"
)

// Line diffs.

// Line is one line of a unified diff: op is ' ', '+', '-' or '@' (lines left out). old and
// new are line numbers, 0 where the line isn't on that side.
type Line struct {
	Op       byte
	Old, New int
	Text     string
}

// TextLines splits s into lines, ignoring the kind of line ending.
func TextLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// maxEdits bounds the search (Myers' algorithm takes memory quadratic in it); beyond it the
// changed middle is shown as all removed, then all added.
const maxEdits = 2000

// Lines compares two files line by line.
func Lines(a, b []string) []Line {
	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	var out []Line
	for i := 0; i < head; i++ {
		out = append(out, Line{' ', i + 1, i + 1, a[i]})
	}
	x, y := head, head
	for _, op := range editScript(a[head:len(a)-tail], b[head:len(b)-tail]) {
		switch op {
		case ' ':
			out = append(out, Line{' ', x + 1, y + 1, a[x]})
			x, y = x+1, y+1
		case '-':
			out = append(out, Line{'-', x + 1, 0, a[x]})
			x++
		case '+':
			out = append(out, Line{'+', 0, y + 1, b[y]})
			y++
		}
	}
	for i := 0; i < tail; i++ {
		out = append(out, Line{' ', x + i + 1, y + i + 1, a[x+i]})
	}
	return out
}

// editScript is the shortest list of ' ', '-' and '+' that turns a into b.
func editScript(a, b []string) []byte {
	n, m := len(a), len(b)
	whole := func() []byte {
		return append(slices.Repeat([]byte{'-'}, n), slices.Repeat([]byte{'+'}, m)...)
	}
	if n == 0 || m == 0 {
		return whole()
	}
	limit := min(n+m, maxEdits)
	v := make([]int, 2*limit+3)
	mid := limit + 1
	var trace [][]int
	for d := 0; d <= limit; d++ {
		// v[-d..d] as it was before this round, for the way back.
		trace = append(trace, slices.Clone(v[mid-d:mid+d+1]))
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[mid+k-1] < v[mid+k+1]) {
				x = v[mid+k+1]
			} else {
				x = v[mid+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x, y = x+1, y+1
			}
			v[mid+k] = x
			if x >= n && y >= m {
				return backtrack(trace, n, m, d)
			}
		}
	}
	return whole()
}

func backtrack(trace [][]int, x, y, d int) []byte {
	var out []byte
	for ; d > 0; d-- {
		prev := trace[d]
		at := func(k int) int { return prev[k+d] }
		k := x - y
		var pk int
		if k == -d || (k != d && at(k-1) < at(k+1)) {
			pk = k + 1
		} else {
			pk = k - 1
		}
		px := at(pk)
		py := px - pk
		for x > px && y > py {
			out = append(out, ' ')
			x, y = x-1, y-1
		}
		if x == px {
			out = append(out, '+')
		} else {
			out = append(out, '-')
		}
		x, y = px, py
	}
	for x > 0 && y > 0 {
		out = append(out, ' ')
		x, y = x-1, y-1
	}
	slices.Reverse(out)
	return out
}

// Hunks keeps the changes and around lines of context, marking what is left out with '@'.
func Hunks(lines []Line, around int) []Line {
	keep := make([]bool, len(lines))
	for i, l := range lines {
		if l.Op == ' ' {
			continue
		}
		for j := max(i-around, 0); j <= min(i+around, len(lines)-1); j++ {
			keep[j] = true
		}
	}
	var out []Line
	skipped := false
	for i, l := range lines {
		if !keep[i] {
			skipped = true
			continue
		}
		if skipped {
			out = append(out, Line{Op: '@'})
			skipped = false
		}
		out = append(out, l)
	}
	if skipped && len(out) > 0 {
		out = append(out, Line{Op: '@'})
	}
	return out
}
