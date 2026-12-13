package tui

import (
	"strings"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

// Finding requests by tag: the tags beside each request, and "#tag" in the search.

type tagIndex struct {
	tags     map[string][]string // by request, folders' tags included
	tagNames []string            // every tag of the collection
	tagsFor  *collection.Collection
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
	var methods []string
	for _, c := range collection.Methods(m.col.Nodes) {
		methods = append(methods, c.Method)
	}
	if err == nil {
		m.filter.Keep(methods, m.tagNames)
	}
}

func (m *Model) tagNote(rel string) string {
	if len(m.tags[rel]) == 0 {
		return ""
	}
	return "#" + clean(strings.Join(m.tags[rel], " #"))
}
