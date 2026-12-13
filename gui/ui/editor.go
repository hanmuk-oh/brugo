package ui

import (
	"fmt"
	"github.com/hanmuk-oh/brugo/internal/runner"
	"image"
	"slices"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// The editor for a request, folder or collection draft.

var methods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "TRACE", "CONNECT"}

var bodyModes = []string{"none", "json", "text", "xml", "sparql", "formUrlEncoded", "multipartForm", "file"}

var bodyLabels = []string{"No Body", "JSON", "Text", "XML", "SPARQL", "Form URL Encoded", "Multipart Form", "File / Binary"}

var requestTypes = []string{"http-request", "graphql-request"}

var requestTypeLabels = []string{"HTTP", "GraphQL"}

type section struct {
	id, label string
}

func sections(d *draft) []section {
	count := func(label string, n int) string {
		if n > 0 {
			return fmt.Sprintf("%s (%d)", label, n)
		}
		return label
	}
	dot := func(label string, on bool) string {
		if on {
			return label + " •"
		}
		return label
	}
	headers := section{"headers", count("Headers", len(d.headers))}
	auth := section{"auth", dot("Auth", d.authMode != "none" && d.authMode != "inherit")}
	vars := section{"vars", count("Vars", len(d.preVars)+len(d.postVars))}
	script := section{"script", dot("Script", d.pre.Len()+d.post.Len() > 0)}
	tests := section{"tests", dot("Tests", d.tests.Len() > 0)}
	docs := section{"docs", dot("Docs", d.docs.Len() > 0)}
	if d.kind == kindCollection {
		return d.col.sections(headers, auth, vars, script, tests, docs)
	}
	if d.kind != kindRequest {
		return []section{headers, auth, vars, script, tests, docs}
	}
	if d.stream != nil {
		return streamSections(d)
	}
	if d.typ == "graphql-request" {
		return []section{
			{"query", "Query"}, headers, auth, vars, script,
			{"assert", count("Assert", len(d.asserts))},
			tests, docs,
			{"settings", "Settings"},
		}
	}
	return []section{
		{"params", count("Params", len(d.params)+len(d.pathParams))},
		{"body", dot("Body", d.bodyMode != "none")},
		headers, auth, vars, script,
		{"assert", count("Assert", len(d.asserts))},
		tests, docs,
		{"settings", "Settings"},
	}
}

// tabRow lays out small tab buttons, wrapping onto more lines when the pane is narrow.
func (u *UI) tabRow(gtx C, widgets []layout.Widget) D {
	x, y, height := 0, 0, 0
	for _, w := range widgets {
		rec, dims := record(gtx, func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			return w(gtx)
		})
		if x+dims.Size.X > gtx.Constraints.Max.X && x > 0 {
			x, y = 0, y+height
		}
		at(gtx, image.Pt(x, y), rec)
		x += dims.Size.X
		height = max(height, dims.Size.Y)
	}
	return D{Size: image.Pt(gtx.Constraints.Max.X, y+height)}
}

// editorPane is the tab bar of a draft and the selected section below it.
func (u *UI) editorPane(gtx C, p *page) D {
	d := p.draft
	secs := sections(d)
	p.section = min(max(p.section, 0), len(secs)-1)
	for i := range u.sectionBtns[:len(secs)] {
		if u.sectionBtns[i].Clicked(gtx) {
			p.section = i
			p.list.Position = layout.Position{}
		}
	}
	var bar []layout.Widget
	for i, s := range secs {
		bar = append(bar, u.tabButton(&u.sectionBtns[i], s.label, i == p.section))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.sectionStrip.layout(u, gtx, bar, p.section) }),
		layout.Rigid(hline),
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D { return u.sectionBody(gtx, p, secs[p.section].id) })
		}),
	)
}

func (u *UI) sectionBody(gtx C, p *page, id string) D {
	d := p.draft
	// Sections made of rows scroll; code sections fill the pane and scroll inside the editor.
	scroll := func(items ...layout.Widget) D {
		return material.List(u.th, &p.list).Layout(gtx, len(items), func(gtx C, i int) D {
			return layout.Inset{Bottom: headGap, Right: 4}.Layout(gtx, items[i])
		})
	}
	title := func(s string) layout.Widget { return u.label(fsSmall, s, colMuted, boldFont) }
	next := func(s string) layout.Widget { // a title with a block above it
		return func(gtx C) D { return layout.Inset{Top: blockGap - headGap}.Layout(gtx, title(s)) }
	}
	switch id {
	case "params":
		u.syncURL(gtx, d)
		items := u.bulkTable(d, "params", "QUERY", &d.params, &d.addParam, d.paramsChanged)
		if len(d.pathParams) > 0 {
			items = append(items, next("PATH"), u.table(&d.pathParams, nil, "name", "value"))
		}
		return scroll(items...)
	case "headers":
		heading := "HEADERS"
		if d.typ == typeGRPC {
			heading = "METADATA"
		}
		return scroll(u.bulkTable(d, "headers", heading, &d.headers, &d.addHeader, nil)...)
	case "vars":
		return scroll(
			title("BEFORE THE REQUEST"), u.table(&d.preVars, &d.addPreVar, "name", "value"),
			next("AFTER THE RESPONSE"), u.table(&d.postVars, &d.addPostVar, "name", "expression, e.g. res.body.id"),
		)
	case "assert":
		return scroll(title("ASSERTIONS"), u.rowsTable(&d.asserts, &d.addAssert, 0.35, "expression, e.g. res.status", u.assertValue()))
	case "auth":
		return scroll(u.authEditor(d))
	case "settings":
		return scroll(u.settingsEditor(d))
	case "message":
		return u.messageEditor(gtx, p)
	case "wssettings":
		return scroll(u.wsSettingsEditor(d))
	case "body":
		return u.bodyEditor(gtx, p)
	case "query":
		return u.graphqlEditor(gtx, d)
	case "script":
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(title("PRE REQUEST")),
			layout.Rigid(vgap(headGap)),
			layout.Flexed(1, func(gtx C) D { return u.code(gtx, &d.pre, `bru.setVar("name", "value");`, langJS) }),
			layout.Rigid(vgap(blockGap)),
			layout.Rigid(title("POST RESPONSE")),
			layout.Rigid(vgap(headGap)),
			layout.Flexed(1, func(gtx C) D { return u.code(gtx, &d.post, `bru.setVar("token", res.body.token);`, langJS) }),
		)
	case "tests":
		return u.code(gtx, &d.tests, "test(\"returns 200\", () => {\n  expect(res.status).to.equal(200);\n});", langJS)
	case "docs":
		return u.docsEditor(gtx, d)
	}
	return u.colSection(gtx, p, id)
}

// code is a bordered monospace multi-line editor filling the space it is given.
func (u *UI) code(gtx C, ed *widget.Editor, hint string, lang int) D {
	gtx.Constraints.Min = gtx.Constraints.Max
	return area(gtx, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return u.codeText(gtx, ed, hint, lang)
	})
}

// table edits key/value rows. add == nil means the rows are fixed (path params).
func (u *UI) table(rows *[]*kvRow, add *widget.Clickable, keyHint, valHint string) layout.Widget {
	return u.rowsTable(rows, add, 0.4, keyHint, u.textValue(valHint))
}

// field is a labelled row of a form.
func (u *UI) field(label string, w layout.Widget) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D {
			if narrow(gtx, 300) {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(u.label(fsBody, label, colMuted, font.Font{})),
					layout.Rigid(vgap(headGap)),
					layout.Rigid(w),
				)
			}
			return textRow(gtx,
				layout.Rigid(fixedWidth(140, u.label(fsBody, label, colMuted, font.Font{}))),
				layout.Flexed(1, w),
			)
		})
	})
}

func (u *UI) check(b *widget.Bool, label string) layout.Widget { return u.checkBox(b, label) }

func (u *UI) choice(dd *dropdown, caption string, values, labels []string, current string, set func(string)) layout.Widget {
	return func(gtx C) D {
		if labels == nil {
			labels = values
		}
		gtx.Constraints.Min.X = 0
		dims, i, ok := u.dropdown(gtx, dd, caption, "", labels, slices.Index(values, current))
		if ok {
			set(values[i])
		}
		return dims
	}
}

func (u *UI) authEditor(d *draft) layout.Widget {
	return func(gtx C) D {
		modes := authModes
		switch {
		case d.kind == kindCollection:
			modes = authModes[1:] // nothing to inherit from
		case d.stream != nil:
			modes = streamAuthModes
		}
		labels := make([]string, len(modes))
		for i, m := range modes {
			labels[i] = authLabels[m]
		}
		d.authDD.alignLeft = true
		d.authDD.off = func(i int) bool { return runner.Lacks(modes[i]) }
		items := []layout.FlexChild{
			u.field("Type", u.choice(&d.authDD, "", modes, labels, d.authMode, func(m string) { d.authMode = m })),
		}
		secrets := false
		for _, f := range d.visibleAuthFields() {
			id := d.authMode + "." + f.key
			if len(f.choices) > 0 {
				items = append(items, u.field(f.label, u.choice(d.authChoice[id], "", f.choices, nil, d.authValue[id], func(v string) { d.authValue[id] = v })))
				continue
			}
			if f.toggle {
				box := d.authCheck[id]
				box.Value = d.authValue[id] == "true"
				items = append(items, u.field(f.label, func(gtx C) D {
					dims := u.check(box, f.hint)(gtx)
					d.authValue[id] = strconv.FormatBool(box.Value)
					return dims
				}))
				continue
			}
			ed := d.auth[id]
			ed.Mask = 0
			if f.secret {
				secrets = true
				if !d.reveal.Value && !strings.HasPrefix(ed.Text(), "{{") {
					ed.Mask = '•'
				}
			}
			items = append(items, u.field(f.label, func(gtx C) D { return u.input(gtx, ed, f.hint) }))
		}
		if secrets {
			items = append(items, u.field("", u.check(&d.reveal, "Show secrets")))
		}
		if d.authMode == "oauth2" {
			items = append(items, layout.Rigid(u.tokenPanel(d)))
		}
		if d.authMode == "inherit" {
			items = append(items, layout.Rigid(u.para(fsBody, "Uses the auth of the enclosing folder or collection.", colMuted, font.Font{})))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
	}
}

func (u *UI) settingsEditor(d *draft) layout.Widget {
	return func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			u.field("URL", u.check(&d.encodeURL, "Encode the URL")),
			u.field("Redirects", u.check(&d.follow, "Follow redirects")),
			u.field("Max redirects", func(gtx C) D { return u.input(gtx, &d.maxRedirects, "5") }),
			u.field("Timeout (ms)", func(gtx C) D { return u.input(gtx, &d.timeout, "from Preferences; 0 = none") }),
			u.field("Tags", u.tagsEditor(d)),
		)
	}
}

func (u *UI) bodyEditor(gtx C, p *page) D {
	d := p.draft
	if d.prettify.Clicked(gtx) {
		u.prettifyInto(&d.body)
	}
	d.bodyDD.alignLeft = true
	bar := func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(u.choice(&d.bodyDD, "Body", bodyModes, bodyLabels, d.bodyMode, d.setBodyMode)),
			layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
			layout.Rigid(func(gtx C) D {
				if d.bodyMode != "json" {
					return D{}
				}
				return u.button(&d.prettify, "Prettify", false, true)(gtx)
			}),
		)
	}
	var content layout.Widget
	switch d.bodyMode {
	case "none":
		content = u.para(fsBody, "This request has no body.", colMuted, font.Font{})
	case "formUrlEncoded", "multipartForm":
		value, share := u.textValue("value"), float32(0.4)
		if d.bodyMode == "multipartForm" {
			value, share = u.multipartValue(), 0.28
		}
		content = func(gtx C) D {
			return material.List(u.th, &p.list).Layout(gtx, 1, func(gtx C, _ int) D {
				return u.rowsTable(&d.form, &d.addForm, share, "name", value)(gtx)
			})
		}
	case "file":
		content = u.fileBody(d, &p.list)
	default:
		lang := langNone
		switch d.bodyMode {
		case "json":
			lang = langJSON
		case "xml":
			lang = langXML
		}
		content = func(gtx C) D { return u.code(gtx, &d.body, "Request body", lang) }
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(bar),
		layout.Rigid(vgap(8)),
		layout.Flexed(1, content),
	)
}

func (u *UI) prettifyInto(ed *widget.Editor) {
	if s, ok := prettyJSON(ed.Text()); ok {
		ed.SetText(s)
	} else if strings.TrimSpace(ed.Text()) != "" {
		u.summary = "Can't prettify: not valid JSON"
	}
}

// graphqlEditor shows the query above its variables or the schema, each in its own pane.
func (u *UI) graphqlEditor(gtx C, d *draft) D {
	if d.prettify.Clicked(gtx) {
		d.body.SetText(prettyGraphQL(d.body.Text()))
	}
	if d.prettifyVars.Clicked(gtx) {
		u.prettifyInto(&d.gqlVars)
	}
	pane := func(title string, btn *widget.Clickable, ed *widget.Editor, hint string, lang int) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, u.label(fsSmall, title, colMuted, boldFont)),
						layout.Rigid(u.button(btn, "Prettify", false, true)),
					)
				}),
				layout.Rigid(vgap(headGap)),
				layout.Flexed(1, func(gtx C) D { return u.code(gtx, ed, hint, lang) }),
			)
		}
	}
	return u.gqlSplit.layout(gtx, true,
		pane("QUERY", &d.prettify, &d.body, "query {\n  me { name }\n}", langGraphQL),
		u.gqlLower(d, pane("", &d.prettifyVars, &d.gqlVars, "{\n  \"id\": 1\n}", langJSON)))
}

// syncURL keeps the URL and the query rows telling the same story.
func (u *UI) syncURL(gtx C, d *draft) {
	if d.url.Text() != d.urlSynced { // the URL was typed in
		d.syncParamsFromURL()
		d.urlSynced = d.url.Text()
		return
	}
	if len(d.params) < d.paramCount { // a row was removed
		d.paramCount = len(d.params)
		d.syncURLFromParams()
		return
	}
	d.paramCount = len(d.params)
	for _, r := range d.params {
		if r.on.Value != r.wasOn || r.key.Text() != r.syncKey || r.val.Text() != r.syncVal {
			d.syncURLFromParams()
			for _, r := range d.params {
				r.wasOn, r.syncKey, r.syncVal = r.on.Value, r.key.Text(), r.val.Text()
			}
			return
		}
	}
}
