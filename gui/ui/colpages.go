package ui

import (
	"fmt"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

// The pages of the collection-only settings sections.

func (u *UI) colSection(gtx C, p *page, id string) D {
	d := p.draft
	if d.col == nil {
		return D{}
	}
	var items []layout.Widget
	switch id {
	case "overview":
		items = u.overview(p)
	case "presets":
		items = u.presetsPage(d.col)
	case "proxy":
		items = u.proxyPage(d.col)
	case "certs":
		items = u.certsPage(d.col)
	case "protobuf":
		items = u.protobufPage(d.col)
	}
	return material.List(u.th, &p.list).Layout(gtx, len(items), func(gtx C, i int) D {
		return layout.Inset{Bottom: 8, Right: 4}.Layout(gtx, items[i])
	})
}

func (u *UI) note(s string) layout.Widget { return u.para(fsSmall, s, colMuted, font.Font{}) }

func (u *UI) formRows(fields ...layout.FlexChild) layout.Widget {
	return func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, fields...) }
}

func (u *UI) line(ed *widget.Editor, hint string) layout.Widget {
	return func(gtx C) D { return u.input(gtx, ed, hint) }
}

func (u *UI) secret(ed *widget.Editor, reveal bool) layout.Widget {
	return func(gtx C) D {
		ed.Mask = 0
		if !reveal && !strings.HasPrefix(ed.Text(), "{{") {
			ed.Mask = '•'
		}
		return u.input(gtx, ed, "")
	}
}

func (u *UI) small(b *widget.Clickable, label string) layout.Widget {
	return func(gtx C) D {
		gtx.Constraints.Min.X = 0
		return u.button(b, label, false, true)(gtx)
	}
}

// pathInput is a path field with a button to choose it.
func (u *UI) pathInput(ed *widget.Editor, pick *widget.Clickable, folder bool, hint string) layout.Widget {
	return func(gtx C) D {
		if pick.Clicked(gtx) {
			u.choosePath(folder, ed.SetText)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, u.line(ed, hint)),
			layout.Rigid(gap(4)),
			layout.Rigid(u.button(pick, "Choose…", false, true)),
		)
	}
}

func (u *UI) presetsPage(c *colSettings) []layout.Widget {
	c.presetDD.off = func(i int) bool { return presetTypes[i] == "grpc" && runner.Lacks("grpc") }
	c.presetDD.alignLeft = true
	return []layout.Widget{
		u.note("Defaults for new requests in this collection."),
		u.formRows(
			u.field("Request type", u.choice(&c.presetDD, "", presetTypes, presetTypeLabels, c.presetType, func(v string) { c.presetType = v })),
			u.field("Base URL", u.line(&c.baseURL, "{{host}}/api/")),
		),
		u.note("New Request starts with this URL."),
	}
}

func (u *UI) proxyPage(c *colSettings) []layout.Widget {
	c.modeDD.alignLeft, c.protoDD.alignLeft = true, true
	items := []layout.Widget{
		u.formRows(u.field("Proxy", u.choice(&c.modeDD, "", proxyModes, proxyModeLabels, c.proxyMode, func(v string) { c.proxyMode = v }))),
	}
	switch c.proxyMode {
	case "inherit":
		return append(items, u.note("Uses the proxy configured in the operating system or environment, if any."))
	case "off":
		return append(items, u.note("Requests of this collection connect directly."))
	}
	fields := []layout.FlexChild{
		u.field("Protocol", u.choice(&c.protoDD, "", proxyProtocols, nil, c.protocol, func(v string) { c.protocol = v })),
		u.field("Host", u.line(&c.host, "proxy.example.com")),
		u.field("Port", u.line(&c.port, "8080")),
		u.field("Auth", u.check(&c.auth, "Proxy needs a username and password")),
	}
	if c.auth.Value {
		fields = append(fields,
			u.field("Username", u.line(&c.user, "")),
			u.field("Password", u.secret(&c.password, c.reveal.Value)),
			u.field("", u.check(&c.reveal, "Show password")))
	}
	fields = append(fields, u.field("Bypass", u.line(&c.noFor, "localhost, *.internal")))
	return append(items, u.formRows(fields...))
}

func (u *UI) certsPage(c *colSettings) []layout.Widget {
	items := []layout.Widget{u.note("Sent to hosts matching the domain (\"*.example.com\" works). Paths are relative to the collection.")}
	for _, r := range c.certs {
		items = append(items, func(gtx C) D {
			if r.del.Clicked(gtx) {
				c.certs = without(c.certs, r)
			}
			r.typeDD.alignLeft = true
			fields := []layout.FlexChild{
				u.field("Domain", u.line(&r.domain, "api.example.com")),
				u.field("Type", u.choice(&r.typeDD, "", certTypes, certTypeLabels, r.typ, func(v string) { r.typ = v })),
			}
			if r.typ == "pfx" {
				fields = append(fields, u.field("PFX file", u.pathInput(&r.pfx, &r.pickPfx, false, "certs/client.pfx")))
			} else {
				fields = append(fields,
					u.field("Certificate file", u.pathInput(&r.cert, &r.pickCert, false, "certs/client.crt")),
					u.field("Key file", u.pathInput(&r.key, &r.pickKey, false, "certs/client.key")))
			}
			fields = append(fields, u.field("Passphrase", u.secret(&r.passphrase, false)),
				layout.Rigid(u.small(&r.del, "Remove")))
			return area(gtx, u.formRows(fields...))
		})
	}
	return append(items, func(gtx C) D {
		if c.addCert.Clicked(gtx) {
			c.certs = append(c.certs, newCertRow(nil))
		}
		return u.addButton(&c.addCert, "Add certificate")(gtx)
	})
}

func (u *UI) protobufPage(c *colSettings) []layout.Widget {
	items := []layout.Widget{u.note("Used by gRPC requests. A request picks server reflection or one of these proto files.")}
	list := func(title string, rows *[]*pathRow, add *widget.Clickable, folder bool, hint string) {
		items = append(items, func(gtx C) D { // apart from what is above it
			return layout.Inset{Top: blockGap - headGap}.Layout(gtx, u.label(fsSmall, title, colMuted, boldFont))
		})
		for _, r := range *rows {
			items = append(items, func(gtx C) D {
				if r.del.Clicked(gtx) {
					*rows = without(*rows, r)
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						if !folder {
							return D{}
						}
						return u.checkBox(&r.on, "")(gtx)
					}),
					layout.Flexed(1, u.pathInput(&r.path, &r.pick, folder, hint)),
					layout.Rigid(u.smallIcon(&r.del, closeIcon, &colFail, true)),
				)
			})
		}
		items = append(items, func(gtx C) D {
			if add.Clicked(gtx) {
				r := newPathRow(nil)
				*rows = append(slices.Clip(*rows), r)
				u.choosePath(folder, r.path.SetText)
			}
			return u.addBelow(add, "Add")(gtx)
		})
	}
	list("PROTO FILES", &c.protos, &c.addProto, false, "proto/service.proto")
	list("IMPORT PATHS", &c.imports, &c.addImport, true, "proto")
	return items
}

// overview is the collection at a glance, with its documentation.
func (u *UI) overview(p *page) []layout.Widget {
	d := p.draft
	methodCount := map[string]int{}
	requests, folders := 0, 0
	for _, n := range u.col.Nodes {
		if n.IsDir {
			folders++
			continue
		}
		requests++
		methodCount[n.Method]++
	}
	var byMethod []string
	for _, m := range methods {
		if methodCount[m] > 0 {
			byMethod = append(byMethod, fmt.Sprintf("%d %s", methodCount[m], m))
		}
	}
	total := fmt.Sprint(requests)
	if len(byMethod) > 0 {
		total += "  (" + strings.Join(byMethod, ", ") + ")"
	}
	format := "OpenCollection (.yml)"
	if u.col.Format == collection.Bru {
		format = "Bru (.bru)"
	}
	row := func(label, value string) layout.FlexChild {
		return u.field(label, u.label(fsBody, value, colFg, font.Font{}))
	}
	return []layout.Widget{
		u.formRows(
			row("Location", u.col.Root),
			row("Format", format),
			row("Requests", total),
			row("Folders", fmt.Sprint(folders)),
			row("Environments", fmt.Sprint(len(u.col.Envs))),
			row("Global environments", fmt.Sprint(len(u.globalEnvs))),
		),
		hline,
		func(gtx C) D {
			if d.col.editDocs.Clicked(gtx) {
				d.preview = false
				for i, s := range sections(d) {
					if s.id == "docs" {
						p.section = i
					}
				}
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, u.label(fsSmall, "DOCUMENTATION", colMuted, boldFont)),
				layout.Rigid(u.button(&d.col.editDocs, "Edit docs", false, true)),
			)
		},
		func(gtx C) D {
			if strings.TrimSpace(d.docs.Text()) == "" {
				return u.note("No documentation yet.")(gtx)
			}
			return u.markdownBlocks(gtx, d.docs.Text())
		},
	}
}
