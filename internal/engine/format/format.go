// Package format reads and writes collection files, .yml and .bru.
//
// Files are mapped to the JSON that Bruno's filestore produces. Keys filestore itself drops
// from a .yml file are dropped here too.
package format

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

type Format string

const (
	YML Format = "yml"
	BRU Format = "bru"
)

// into turns filestore-shaped JSON into a model type.
func into(m M, v any) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// from turns a model type back into filestore-shaped JSON.
func from(v any) (M, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m M
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	return m, d.Decode(&m)
}

func read(b []byte, f Format, bru func(string) (M, error), yml func(M) (M, error)) (M, error) {
	b = bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF}) // BOM
	switch f {
	case BRU:
		return bru(string(b))
	case YML:
		doc, err := parseYAML(b)
		if err != nil {
			return nil, err
		}
		return yml(doc)
	}
	return nil, fmt.Errorf("format: unsupported format %q", f)
}

func check(f Format) error {
	if f != YML && f != BRU {
		return fmt.Errorf("format: unsupported format %q", f)
	}
	return nil
}

func ParseRequest(b []byte, f Format) (*model.Item, error) {
	m, err := read(b, f, bruItem, ymlItem)
	if err != nil {
		return nil, err
	}
	it := &model.Item{}
	if err := into(m, it); err != nil {
		return nil, err
	}
	fileValues(it.Request.Body.MultipartForm)
	return it, nil
}

// fileValues makes multipart file values the []string the model promises.
func fileValues(l []model.KV) {
	for i, kv := range l {
		if a, ok := kv.Value.([]any); ok && kv.Type == "file" {
			s := make([]string, len(a))
			for j, v := range a {
				s[j] = str(v)
			}
			l[i].Value = s
		}
	}
}

func StringifyRequest(it *model.Item, f Format) ([]byte, error) {
	if err := check(f); err != nil {
		return nil, err
	}
	m, err := from(it)
	if err != nil {
		return nil, err
	}
	if f == BRU {
		return writeBruItem(m)
	}
	return writeYmlItem(m)
}

func toRoot(m M) (*model.Root, error) {
	r := &model.Root{}
	return r, into(m, r)
}

func ParseFolder(b []byte, f Format) (*model.Root, error) {
	m, err := read(b, f, bruRoot, func(d M) (M, error) { return ymlFolder(d), nil })
	if err != nil {
		return nil, err
	}
	return toRoot(m)
}

func StringifyFolder(r *model.Root, f Format) ([]byte, error) {
	if err := check(f); err != nil {
		return nil, err
	}
	m, err := from(r)
	if err != nil {
		return nil, err
	}
	if f == BRU {
		return writeBruRoot(m, true), nil
	}
	return writeYmlFolder(m)
}

// ParseCollection returns the settings of bruno.json's kind too, where the file holds them
// (opencollection.yml); for collection.bru config is nil.
func ParseCollection(b []byte, f Format) (config map[string]any, root *model.Root, err error) {
	m, err := read(b, f, bruRoot, func(d M) (M, error) {
		c, r := ymlCollection(d)
		config = c
		return r, nil
	})
	if err != nil {
		return nil, nil, err
	}
	root, err = toRoot(m)
	return config, root, err
}

func StringifyCollection(config map[string]any, root *model.Root, f Format) ([]byte, error) {
	if err := check(f); err != nil {
		return nil, err
	}
	m, err := from(root)
	if err != nil {
		return nil, err
	}
	if f == BRU {
		return writeBruRoot(m, false), nil
	}
	c, err := from(config)
	if err != nil {
		return nil, err
	}
	return writeYmlCollection(c, m)
}

// ParseEnvironment gives no name for .bru, where the file name is the name.
func ParseEnvironment(b []byte, f Format) (*model.Environment, error) {
	m, err := read(b, f, bruEnvironment, ymlEnvironment)
	if err != nil {
		return nil, err
	}
	e := &model.Environment{}
	return e, into(m, e)
}

func StringifyEnvironment(e *model.Environment, f Format) ([]byte, error) {
	if err := check(f); err != nil {
		return nil, err
	}
	m, err := from(e)
	if err != nil {
		return nil, err
	}
	if f == BRU {
		return writeBruEnvironment(m), nil
	}
	return writeYmlEnvironment(m)
}
