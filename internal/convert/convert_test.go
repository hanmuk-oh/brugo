package convert

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func imports(t *testing.T, source string) (Result, string) {
	t.Helper()
	got, err := Run("import", map[string]any{"source": source, "parent": t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	filepath.WalkDir(got.Root, func(p string, d os.DirEntry, err error) error {
		if !d.IsDir() {
			b, _ := os.ReadFile(p)
			all.Write(b)
		}
		return nil
	})
	return got, all.String()
}

func TestOpenAPIRefsStayInTheSpecFolder(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "secret.yaml"), "get: {summary: Leaked, responses: {'200': {description: ok}}}\n")
	spec := filepath.Join(dir, "spec", "api.yaml")
	write(t, spec, `openapi: 3.0.0
info: {title: T, version: '1'}
paths:
  /in: {$ref: './in.yaml'}
  /out: {$ref: '../secret.yaml'}
  /loop: {$ref: './loop.yaml#/a'}
`)
	write(t, filepath.Join(dir, "spec", "in.yaml"), "get: {summary: Inside, responses: {'200': {description: ok}}}\n")
	write(t, filepath.Join(dir, "spec", "loop.yaml"), "a: {$ref: '#/a'}\n")

	got, text := imports(t, spec)
	if !strings.Contains(text, "Inside") || strings.Contains(text, "Leaked") {
		t.Errorf("files:\n%s", text)
	}
	if !strings.Contains(strings.Join(got.Issues, "\n"), "outside the spec's folder") {
		t.Errorf("issues = %q", got.Issues)
	}
}

func TestWSDLReadsItsSchema(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "t.xsd"), `<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:x"><xsd:element name="Add"><xsd:complexType><xsd:sequence><xsd:element name="addend" type="xsd:int"/></xsd:sequence></xsd:complexType></xsd:element></xsd:schema>`)
	write(t, filepath.Join(dir, "c.wsdl"), `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:soap="http://schemas.xmlsoap.org/wsdl/soap/" xmlns:tns="urn:x" xmlns:xsd="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:x" name="Calc">
 <types><xsd:schema targetNamespace="urn:x"><xsd:include schemaLocation="t.xsd"/></xsd:schema></types>
 <message name="In"><part name="p" element="tns:Add"/></message>
 <portType name="P"><operation name="Add"><input message="tns:In"/></operation></portType>
 <binding name="B" type="tns:P"><soap:binding transport="http://schemas.xmlsoap.org/soap/http"/><operation name="Add"><soap:operation soapAction="a"/><input><soap:body use="literal"/></input></operation></binding>
 <service name="S"><port name="Pt" binding="tns:B"><soap:address location="http://x/soap"/></port></service>
</definitions>`)
	got, text := imports(t, filepath.Join(dir, "c.wsdl"))
	if !strings.Contains(text, "addend") {
		t.Errorf("issues %q, files:\n%s", got.Issues, text)
	}
}

func TestExportAndRenameBru(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "bruno.json"), `{"version":"1","name":"Old","type":"collection","ignore":["skipped"]}`)
	write(t, filepath.Join(root, "F", "r.bru"), "meta {\n  name: Kept\n  type: http\n  seq: 1\n}\n\nget {\n  url: http://x\n}\n")
	write(t, filepath.Join(root, "skipped", "s.bru"), "meta {\n  name: Ignored\n  type: http\n}\n\nget {\n  url: http://x\n}\n")
	write(t, filepath.Join(root, "environments", "dev.bru"), "vars:secret [\n  token\n]\n")

	if _, err := Run("rename", map[string]any{"root": root, "name": "New"}); err != nil {
		t.Fatal(err)
	}
	if name, _ := collection.NameOf(root); name != "New" {
		t.Errorf("name = %q", name)
	}
	file := filepath.Join(t.TempDir(), "out.json")
	if _, err := Run("export", map[string]any{"root": root, "format": "bruno", "file": file}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(file)
	for _, want := range []string{`"name": "New"`, `"Kept"`, `"token"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s missing:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), "Ignored") {
		t.Errorf("an ignored folder was exported:\n%s", b)
	}
}
