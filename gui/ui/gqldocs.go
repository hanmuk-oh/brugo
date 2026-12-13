package ui

import (
	"image/color"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/gqlschema"
)

// The schema tab of a GraphQL request: fetching by introspection and browsing what it says.

type gqlState struct {
	schema  *gqlschema.Schema
	err     string
	loading bool
	seq     int

	docs   bool     // the pane under the query shows the schema, not the variables
	trail  []docRef // where the explorer is; empty = the start
	search widget.Editor
	list   widget.List
	rows   []widget.Clickable

	tabs        [2]widget.Clickable
	load, back  widget.Clickable
	searchedFor string
}

type docRef = gqlschema.Ref

func (u *UI) gqlFor(key string) *gqlState {
	g := u.gql[key]
	if g == nil {
		g = &gqlState{}
		g.search.SingleLine = true
		g.list.Axis = layout.Vertical
		u.gql[key] = g
	}
	return g
}

// loadSchema introspects the endpoint of d, sent the way the request would be.
func (u *UI) loadSchema(d *draft) {
	g := u.gqlFor(d.path)
	if g.loading {
		return
	}
	g.seq++
	seq, gen := g.seq, u.gen
	g.loading, g.err = true, ""
	var out map[string]any
	var err error
	done := make(chan struct{})
	u.engine.Stream("gqlSchema", map[string]any{"path": d.path, "draft": d.applyCopy()}, nil, func(o map[string]any, e error) {
		out, err = o, e
		close(done)
	})
	u.job(func() { <-done }, func() {
		if gen != u.gen || seq != g.seq {
			return
		}
		g.loading = false
		var s *gqlschema.Schema
		if err == nil {
			s, err = gqlschema.Parse(out["schema"])
		}
		if err != nil {
			g.err = err.Error()
			return
		}
		g.schema, g.trail = s, nil
		g.list.Position = layout.Position{}
	})
}

// gqlSuggest is the schema's completion for the query editor of the selected request.
func (u *UI) gqlSuggest(text []rune, caret int, forced bool) (int, []suggestion, bool) {
	g := u.gql[u.selected]
	if g == nil || g.schema == nil {
		return 0, nil, false
	}
	return g.schema.Complete(text, caret, forced)
}

// gqlLower is the pane under the query: the variables, or the schema explorer.
func (u *UI) gqlLower(d *draft, variables layout.Widget) layout.Widget {
	return func(gtx C) D {
		g := u.gqlFor(d.path)
		for i := range g.tabs {
			if !g.tabs[i].Clicked(gtx) {
				continue
			}
			g.docs = i == 1
			if g.docs {
				u.gqlSplit.ratio = min(u.gqlSplit.ratio, 0.4)
				if g.schema == nil && g.err == "" {
					u.loadSchema(d)
				}
			} else {
				u.gqlSplit.ratio = u.splitShare("graphql", 0.65)
			}
		}
		schema := "Schema"
		if g.schema != nil {
			schema = "Schema ✓"
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(u.tabButton(&g.tabs[0], "Variables", !g.docs)),
					layout.Rigid(u.tabButton(&g.tabs[1], schema, g.docs)),
				)
			}),
			layout.Rigid(hline),
			layout.Rigid(vgap(6)),
			layout.Flexed(1, func(gtx C) D {
				if !g.docs {
					return variables(gtx)
				}
				return u.docsPane(gtx, d, g)
			}),
		)
	}
}

// docColor is how each part of a docs line is shown.
func docColor(r gqlschema.Role) color.NRGBA {
	switch r {
	case gqlschema.Name:
		return synKey
	case gqlschema.TypeName:
		return colCyan
	case gqlschema.Value:
		return synNumber
	case gqlschema.Warning:
		return colWarn
	}
	return colMuted
}

func (u *UI) docsPane(gtx C, d *draft, g *gqlState) D {
	if g.load.Clicked(gtx) {
		u.loadSchema(d)
	}
	if g.back.Clicked(gtx) {
		if g.search.Len() > 0 {
			g.search.SetText("")
		} else if len(g.trail) > 0 {
			g.trail = g.trail[:len(g.trail)-1]
		}
		g.list.Position = layout.Position{}
	}
	query := strings.TrimSpace(g.search.Text())
	if query != g.searchedFor {
		g.searchedFor, g.list.Position = query, layout.Position{}
	}
	var lines []gqlschema.Line
	if g.schema != nil {
		var at docRef
		if n := len(g.trail); n > 0 {
			at = g.trail[n-1]
		}
		if query != "" {
			lines = g.schema.Search(query)
		} else {
			lines = g.schema.Page(at)
		}
		for len(g.rows) < len(lines) {
			g.rows = append(g.rows, widget.Clickable{})
		}
		for i := range lines {
			if lines[i].To != nil && g.rows[i].Clicked(gtx) {
				g.trail = append(g.trail, *lines[i].To)
				g.search.SetText("")
				g.list.Position = layout.Position{}
				lines = g.schema.Page(*lines[i].To)
				for len(g.rows) < len(lines) {
					g.rows = append(g.rows, widget.Clickable{})
				}
				break
			}
		}
	}

	title := "Schema"
	if n := len(g.trail); n > 0 && query == "" {
		title = g.trail[n-1].Type
		if f := g.trail[n-1].Field; f != "" {
			title += "." + f
		}
	}
	label := "Load schema"
	if g.schema != nil {
		label = "Reload"
	}
	if g.loading {
		label = "Loading…"
	}
	items := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if g.schema == nil || len(g.trail) == 0 && query == "" {
						return D{}
					}
					gtx.Constraints.Min.X = 0
					return layout.Inset{Right: 8}.Layout(gtx, u.buttonWith(&g.back, arrowLeft, "Back", false, true))
				}),
				layout.Flexed(1, u.label(fsBody, title, colFg, boldFont)),
				layout.Rigid(u.button(&g.load, label, g.schema == nil, !g.loading)),
			)
		}),
		layout.Rigid(vgap(6)),
	}
	if g.err != "" {
		items = append(items, layout.Rigid(u.para(fsBody, "Couldn't load the schema: "+g.err, colFail, font.Font{})), layout.Rigid(vgap(6)))
	}
	if g.schema == nil {
		if g.err == "" && !g.loading {
			items = append(items, layout.Rigid(u.note("Sends an introspection query to the request's URL, with its headers and auth.")))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
	}
	items = append(items,
		layout.Rigid(func(gtx C) D { return u.input(gtx, &g.search, "Search types and fields") }),
		layout.Rigid(vgap(4)),
		layout.Flexed(1, func(gtx C) D {
			return material.List(u.th, &g.list).Layout(gtx, len(lines), func(gtx C, i int) D {
				if i >= len(lines) {
					return D{}
				}
				return u.docLine(gtx, &g.rows[i], lines[i])
			})
		}),
	)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
}

func (u *UI) docLine(gtx C, click *widget.Clickable, line gqlschema.Line) D {
	if line.Head != "" {
		return layout.Inset{Top: 8, Bottom: 2, Left: 6}.Layout(gtx, u.label(fsCaption, line.Head, colMuted, boldFont))
	}
	body := func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Inset{Top: 3, Bottom: 3, Left: 6, Right: 10}.Layout(gtx, func(gtx C) D {
			var rows []layout.FlexChild
			if len(line.Parts) > 0 {
				rows = append(rows, layout.Rigid(func(gtx C) D { return u.coloured(gtx, line.Parts) }))
			}
			if line.Note != "" {
				rows = append(rows, layout.Rigid(func(gtx C) D {
					l := material.Label(u.th, fsSmall, line.Note)
					l.Color, l.MaxLines = colMuted, 4
					return l.Layout(gtx)
				}))
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
		})
	}
	if line.To == nil {
		return body(gtx)
	}
	return click.Layout(gtx, func(gtx C) D {
		dims, rec := D{}, func(gtx C) D { return body(gtx) }
		call, d := record(gtx, rec)
		dims = d
		if click.Hovered() {
			g := gtx
			g.Constraints = layout.Exact(dims.Size)
			fill(g, colHover)
		}
		call.Add(gtx.Ops)
		return dims
	})
}

// coloured lays monospace parts out as one wrapping line.
func (u *UI) coloured(gtx C, parts []gqlschema.Part) D {
	var widgets []layout.Widget
	for _, p := range parts {
		widgets = append(widgets, func(gtx C) D {
			l := material.Label(u.th, codeSp(12), p.Text)
			l.Color, l.Font, l.WrapPolicy = docColor(p.Role), monoFont, text.WrapGraphemes
			return l.Layout(gtx)
		})
	}
	return u.tabRow(gtx, widgets)
}
