package tui

import (
	"path"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

// Finding requests by tag: the tags beside each request, the line of tags above the tree (f
// goes through them), and "#tag" in the search.

type tagIndex struct {
	tags      map[string][]string // by request, folders' tags included
	tagNames  []string            // every tag of the collection
	tagsFor   *collection.Collection
	tagFilter string // only requests with it are listed, "" = all
}

// syncTags reads the tags again when the tree was. The engine answers between commands, so a
// run is waited out.
func (m *Model) syncTags() {
	if m.col == m.tagsFor || m.runState.running() {
		return
	}
	m.tagsFor = m.col
	tags, err := m.eng.Tags()
	if err != nil {
		m.status = "Couldn't read the tags: " + err.Error()
	}
	m.tags, m.tagNames = tags, collection.AllTags(tags)
	if !slices.Contains(m.tagNames, m.tagFilter) {
		m.tagFilter = ""
	}
}

func (m *Model) setTagFilter(tag string) {
	m.tagFilter, m.treeTop = tag, 0
}

// nextTag goes from all requests through the tags and back.
func (m *Model) nextTag() {
	m.syncTags()
	i := slices.Index(m.tagNames, m.tagFilter) + 1 // -1, all, becomes the first
	if i >= len(m.tagNames) {
		m.setTagFilter("")
		return
	}
	m.setTagFilter(m.tagNames[i])
}

// tagged lists the requests with the filter's tag, their folders written into the names.
func (m *Model) tagged() []collection.Node {
	q := collection.ParseQuery("#"+m.tagFilter, m.tagNames)
	var out []collection.Node
	for _, n := range m.col.Nodes {
		if n.IsDir || !q.Match(n, m.tags[n.Rel]) {
			continue
		}
		if dir := path.Dir(n.Rel); dir != "." {
			n.Name = dir + "/" + n.Name
		}
		n.Depth = 0
		out = append(out, n)
	}
	return out
}

func (m *Model) tagNote(rel string) string {
	if len(m.tags[rel]) == 0 {
		return ""
	}
	return "#" + clean(strings.Join(m.tags[rel], " #"))
}

// tagLines is how many lines the tags take above the tree.
func (m *Model) tagLines() int {
	m.syncTags()
	if len(m.tagNames) == 0 {
		return 0
	}
	return 1
}

// tagLine is the tags to click, as many as fit; the one filtered by always does.
func (m *Model) tagLine(w int) string {
	start := 0
	// Scroll so that the chosen one is in sight.
	if at := slices.Index(m.tagNames, m.tagFilter); at >= 0 {
		for start < at {
			used := 0
			for _, t := range m.tagNames[start : at+1] {
				used += lipgloss.Width("#"+clean(t)) + 1
			}
			if used <= w {
				break
			}
			start++
		}
	}
	line, used := "", 0
	for i := start; i < len(m.tagNames); i++ {
		t := m.tagNames[i]
		s := cut("#"+clean(t), w)
		n := lipgloss.Width(s) + 1
		if used+n-1 > w {
			break
		}
		if t == m.tagFilter {
			s = chosen.Render(s)
		} else {
			s = muted.Render(s)
		}
		line, used = line+m.z.Mark("tag:"+strconv.Itoa(i), s)+" ", used+n
	}
	return line
}

func (m *Model) clickTag(msg tea.MouseClickMsg) bool {
	for i, t := range m.tagNames {
		if m.in("tag:"+strconv.Itoa(i), msg) {
			if t == m.tagFilter {
				t = ""
			}
			m.setTagFilter(t)
			return true
		}
	}
	return false
}

func init() {
	register(func(m *Model) []command {
		m.syncTags()
		var out []command
		add := func(title, tag string) {
			out = append(out, command{title: title, detail: "f", do: func() tea.Cmd { m.setTagFilter(tag); return nil }})
		}
		if m.tagFilter != "" {
			add("Show All Requests", "")
		}
		for _, t := range m.tagNames {
			add("Show only #"+clean(t), t)
		}
		return out
	})
}
