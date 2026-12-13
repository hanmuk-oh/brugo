package ui

import (
	"fmt"
	"strings"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Finding requests by tag: the tags beside each request, and "#tag" in the
// filter box and the palette.

type tagIndex struct {
	tags      map[string][]string // by request, folders' tags included
	tagNames  []string            // every tag of the collection
	tagCounts map[string]int      // requests carrying each
	tagsKey   string              // what tags were read for
}

// syncTags reads the tags again when the tree was. The engine answers between commands, so a
// run is waited out.
func (u *UI) syncTags() {
	if u.col == nil || u.run != nil || !u.engine.Resident() {
		return
	}
	key := fmt.Sprintf("%d|%p", u.gen, u.col)
	if key == u.tagsKey {
		return
	}
	u.tagsKey = key
	u.call("tags", nil, func(out map[string]any) {
		u.tags = runner.ParseTags(out)
		u.tagNames = collection.AllTags(u.tags)
		u.tagCounts = map[string]int{}
		for _, tags := range u.tags {
			for _, t := range tags {
				u.tagCounts[t]++
			}
		}
		var methods []string
		for _, m := range collection.Methods(u.col.Nodes) {
			methods = append(methods, m.Method)
		}
		u.picked.Keep(methods, u.tagNames)
	})
}

// tagNote is the tags of a request as the tree and the palette show them.
func (u *UI) tagNote(rel string) string {
	if len(u.tags[rel]) == 0 {
		return ""
	}
	return "#" + strings.Join(u.tags[rel], " #")
}
