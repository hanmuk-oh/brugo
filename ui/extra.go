package ui

import (
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"
)

// The parts of a draft beyond the basic editor: bulk edit, binary body, tags, Markdown
// preview and the collection's brunoConfig sections.

type draftExtra struct {
	bulks    map[string]*bulkState
	files    []*fileRow
	fileSel  widget.Enum // id of the file the binary body sends
	fileSeq  int
	addFile  widget.Clickable
	tags     []*tagChip
	tagInput widget.Editor
	tagError string
	col      *colSettings // collection only
	preview  bool         // docs shown rendered
	docsBtns [2]widget.Clickable
	docsList widget.List
	stream   *streamDraft // WebSocket and gRPC requests only
}

func (d *draft) loadExtra() {
	d.bulks = map[string]*bulkState{}
	d.docsList.Axis = layout.Vertical
	switch d.kind {
	case kindCollection:
		d.col = loadColSettings(d.config)
	case kindRequest:
		d.loadFiles()
		d.loadTags()
		if d.isStream() {
			d.loadStream()
		}
	}
}

func (d *draft) snapshotExtra(w func(string)) {
	if d.col != nil {
		for _, s := range d.col.snapshots() {
			w(s)
		}
	}
	for _, t := range d.tags {
		w(t.name)
	}
	if d.stream != nil {
		d.snapshotStream(w)
	}
	if d.bodyMode == "file" {
		w(d.fileSel.Value)
		for _, f := range d.files {
			w(f.id)
			w(f.path.Text())
			w(f.ctype.Text())
		}
	}
}

func (d *draft) applyExtra(body map[string]any) {
	d.applyTags()
	d.applyFiles(body)
}

// formList is rowsToList for a form body. Multipart parts need a type: the engine skips rows
// without one when it runs unsaved edits.
func formList(rows []*kvRow, mode string) []any {
	list := rowsToList(rows, "")
	if mode == "multipartForm" {
		for _, e := range list {
			if m := e.(map[string]any); str(m["type"]) == "" {
				m["type"] = "text"
			}
		}
	}
	return list
}

func lines(s ...string) string { return strings.Join(s, "\x01") }
