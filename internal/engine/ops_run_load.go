package engine

// The collection as a tree, ordered and merged the way @usebruno/cli does it.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hanmuk-oh/brugo/internal/engine/format"
	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

type rnNode struct {
	name   string // file or folder name
	rel    string // collection-relative, "/" separated, "" for the collection
	folder bool
	seq    int
	root   *model.Root // folder settings, may be nil
	item   *model.Item // request
	kids   []*rnNode
	parent *rnNode
}

type rnCollection struct {
	dir      string
	format   format.Format
	config   map[string]any
	root     *model.Root // never nil
	tree     *rnNode
	byRel    map[string]*rnNode
	warnings []string
}

func rnFormatOf(dir string) format.Format {
	if _, err := os.Stat(filepath.Join(dir, "opencollection.yml")); err == nil {
		return format.YML
	}
	return format.BRU
}

func (c *rnCollection) rootFile() string {
	if c.format == format.YML {
		return filepath.Join(c.dir, "opencollection.yml")
	}
	return filepath.Join(c.dir, "collection.bru")
}

// rnReadRoot reads the collection's own file and settings.
func rnReadRoot(dir string, f format.Format) (map[string]any, *model.Root, error) {
	c := &rnCollection{dir: dir, format: f}
	var config map[string]any
	root := &model.Root{}
	b, err := os.ReadFile(c.rootFile())
	switch {
	case err == nil:
		cfg, r, err := format.ParseCollection(b, f)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", filepath.Base(c.rootFile()), err)
		}
		config = cfg
		if r != nil {
			root = r
		}
	case f == format.YML || !os.IsNotExist(err):
		return nil, nil, err
	}
	if f == format.BRU {
		b, err := os.ReadFile(filepath.Join(dir, "bruno.json"))
		if err != nil {
			return nil, nil, fmt.Errorf("you can run only at the root of a collection: %w", err)
		}
		if err := json.Unmarshal(b, &config); err != nil {
			return nil, nil, fmt.Errorf("bruno.json: %w", err)
		}
	}
	return config, root, nil
}

func rnLoadCollection(dir string) (*rnCollection, error) {
	if dir == "" {
		return nil, errors.New("no collection open")
	}
	c := &rnCollection{dir: dir, format: rnFormatOf(dir), byRel: map[string]*rnNode{}}
	var err error
	if c.config, c.root, err = rnReadRoot(dir, c.format); err != nil {
		return nil, err
	}
	c.tree = &rnNode{folder: true}
	c.byRel[""] = c.tree
	return c, c.walk(c.tree)
}

func (c *rnCollection) walk(n *rnNode) error {
	dir := filepath.Join(c.dir, filepath.FromSlash(n.rel))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	ext := "." + string(c.format)
	var folders, requests []*rnNode
	for _, e := range entries {
		kid := &rnNode{name: e.Name(), rel: path.Join(n.rel, e.Name()), parent: n}
		if e.IsDir() {
			if e.Name() == ".git" || e.Name() == "node_modules" || kid.rel == "environments" {
				continue
			}
			kid.folder = true
			b, err := os.ReadFile(filepath.Join(dir, e.Name(), "folder"+ext))
			if err == nil {
				if kid.root, err = format.ParseFolder(b, c.format); err != nil {
					return fmt.Errorf("%s/folder%s: %w", kid.rel, ext, err)
				}
				kid.seq = kid.root.Meta.Seq
			} else if !os.IsNotExist(err) {
				return err
			}
			if err := c.walk(kid); err != nil {
				return err
			}
			folders = append(folders, kid)
		} else {
			switch e.Name() {
			case "folder" + ext, "collection" + ext, "opencollection" + ext:
				continue
			}
			if filepath.Ext(e.Name()) != ext {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err == nil {
				kid.item, err = format.ParseRequest(b, c.format)
			}
			if err != nil {
				c.warnings = append(c.warnings, fmt.Sprintf("Skipping invalid file %s: %v", kid.rel, err))
				continue
			}
			kid.seq = kid.item.Seq
			requests = append(requests, kid)
		}
		c.byRel[kid.rel] = kid
	}
	slices.SortStableFunc(requests, func(a, b *rnNode) int { return cmp.Compare(a.seq, b.seq) })
	n.kids = append(rnByNameThenSeq(folders), requests...)
	return nil
}

// rnByNameThenSeq is Bruno's folder order: by name, then those with a seq inserted at it.
func rnByNameThenSeq(nodes []*rnNode) []*rnNode {
	slices.SortStableFunc(nodes, func(a, b *rnNode) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.name), strings.ToLower(b.name)), cmp.Compare(a.name, b.name))
	})
	var groups [][]*rnNode
	var with []*rnNode
	for _, n := range nodes {
		if n.seq > 0 {
			with = append(with, n)
		} else {
			groups = append(groups, []*rnNode{n})
		}
	}
	slices.SortStableFunc(with, func(a, b *rnNode) int { return cmp.Compare(a.seq, b.seq) })
	for _, n := range with {
		at := n.seq - 1
		if at < len(groups) && groups[at][0].seq == n.seq {
			groups[at] = append(groups[at], n)
			continue
		}
		groups = slices.Insert(groups, min(at, len(groups)), []*rnNode{n})
	}
	return slices.Concat(groups...)
}

// requests are those under n, in run order.
func (n *rnNode) requests(recursive bool) []*rnNode {
	var out []*rnNode
	for _, k := range n.kids {
		switch {
		case !k.folder:
			out = append(out, k)
		case recursive:
			out = append(out, k.requests(true)...)
		}
	}
	return out
}

// folders are the folders around n, outermost first.
func (n *rnNode) folders() []*rnNode {
	var out []*rnNode
	for p := n.parent; p != nil && p.parent != nil; p = p.parent {
		out = append(out, p)
	}
	slices.Reverse(out)
	return out
}

// rnMerged is a request with what it inherits.
type rnMerged struct {
	node                       *rnNode
	req                        model.Request // headers and auth merged
	name, typ                  string
	settings                   map[string]any
	tags                       []string
	collVars, folderVars, vars map[string]any
	postVars                   []model.KV
	preScripts, postScripts    []string
	tests                      []string
}

func rnMergeItem(c *rnCollection, n *rnNode, item *model.Item) *rnMerged {
	m := &rnMerged{
		node: n, req: item.Request, name: item.Name, typ: item.Type, settings: item.Settings, tags: item.Tags,
		collVars: map[string]any{}, folderVars: map[string]any{}, vars: map[string]any{},
	}
	if m.name == "" {
		m.name = strings.TrimSuffix(n.name, filepath.Ext(n.name))
	}
	levels := []*model.Root{c.root}
	for _, f := range n.folders() {
		if f.root != nil {
			levels = append(levels, f.root)
		}
	}

	var headers []model.KV
	at := map[string]int{}
	addHeaders := func(list []model.KV) {
		for _, h := range list {
			if !h.Enabled {
				continue
			}
			if i, ok := at[h.Name]; ok {
				headers[i] = h
			} else {
				at[h.Name] = len(headers)
				headers = append(headers, h)
			}
		}
	}
	var postVars []model.KV
	postAt := map[string]int{}
	addPost := func(list []model.KV) {
		for _, v := range list {
			if !v.Enabled {
				continue
			}
			if i, ok := postAt[v.Name]; ok {
				postVars[i] = v
			} else {
				postAt[v.Name] = len(postVars)
				postVars = append(postVars, v)
			}
		}
	}
	addVars := func(into map[string]any, list []model.KV) {
		for _, v := range list {
			if v.Enabled {
				into[v.Name] = v.Value
			}
		}
	}
	code := func(p *string, to *[]string) {
		if p != nil && strings.TrimSpace(*p) != "" {
			*to = append(*to, *p)
		}
	}

	auth := c.root.Request.Auth
	var post, tests []string
	for i, l := range levels {
		addHeaders(l.Request.Headers)
		addPost(l.Request.Vars.Res)
		code(l.Request.Script.Req, &m.preScripts)
		code(l.Request.Script.Res, &post)
		code(l.Request.Tests, &tests)
		if i == 0 {
			addVars(m.collVars, l.Request.Vars.Req)
			continue
		}
		addVars(m.folderVars, l.Request.Vars.Req)
		if a := l.Request.Auth; a.Mode != "" && a.Mode != "none" && a.Mode != "inherit" {
			auth = a
		}
	}
	addHeaders(item.Request.Headers)
	addPost(item.Request.Vars.Res)
	addVars(m.vars, item.Request.Vars.Req)
	code(item.Request.Script.Req, &m.preScripts)
	code(item.Request.Script.Res, &post)
	code(item.Request.Tests, &tests)

	flow, _ := c.config["scripts"].(map[string]any)
	if flow["flow"] != "sequential" { // "sandwich": outside in before, inside out after
		slices.Reverse(post)
		slices.Reverse(tests)
	}
	m.postScripts, m.tests, m.postVars = post, tests, postVars
	m.req.Headers = headers
	if m.req.Auth.Mode == "inherit" {
		m.req.Auth = auth
	}
	if m.req.Auth.Mode == "" || m.req.Auth.Mode == "inherit" {
		m.req.Auth.Mode = "none"
	}
	return m
}

// saveVars writes a script's changes to the collection variables into the collection file.
func (c *rnCollection) saveVars(set map[string]any, gone []string) error {
	old, err := os.ReadFile(c.rootFile())
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	// Read again, so that edits made since the run started survive.
	config, root, err := rnReadRoot(c.dir, c.format)
	if err != nil {
		return err
	}
	list, changed := rnEditVars(root.Request.Vars.Req, set, gone, nil, nil)
	if !changed {
		return nil
	}
	root.Request.Vars.Req = list
	if c.format == format.BRU {
		config = nil
	}
	out, err := format.StringifyCollection(config, root, c.format)
	if err != nil {
		return err
	}
	return rnWrite(c.rootFile(), out, old)
}
