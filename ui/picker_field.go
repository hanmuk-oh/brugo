package ui

import (
	"path/filepath"
	"slices"
	"strings"
)

// The browser as used to fill a form field: it returns a folder, or a file to import.

func importable(name string) bool {
	return slices.Contains([]string{".json", ".yaml", ".yml", ".wsdl", ".xml"}, strings.ToLower(filepath.Ext(name)))
}

func (p *picker) fieldLabel() (string, bool) {
	e := p.selectedEntry()
	switch {
	case p.mode != pickFolder && p.mode != pickFile && p.mode != pickAny:
		return "", false
	case p.mode != pickFolder && e != nil && !e.file:
		return "Enter folder", true
	case p.mode != pickFolder:
		return "Choose file", true
	}
	return "Choose folder", true
}

func (p *picker) acceptField() {
	e := p.selectedEntry()
	switch {
	case p.mode == pickFolder && e != nil:
		p.result = e.path
	case p.mode == pickFolder:
		p.result = p.dir
	case e != nil && e.file:
		p.result = e.path
	case e != nil:
		p.cd(e.path)
	default:
		p.err = "Pick a file"
	}
}
