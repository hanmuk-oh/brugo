package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

const postmanSample = `{
 "info": {"name": "Shop", "schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
 "item": [
  {"name": "..", "item": [
    {"name": "Get", "request": {"method": "GET", "url": "http://x/1"}},
    {"name": "get", "request": {"method": "DELETE", "url": "http://x/2"}},
    {"name": "folder", "request": {"method": "PUT", "url": "http://x/3"}}
  ]},
  {"name": "environments", "item": [{"name": "Kept", "request": {"method": "GET", "url": "http://x/4"}}]},
  {"name": "Post", "request": {"method": "POST", "url": {"raw": "{{host}}/p?a=1"},
    "header": [{"key": "X-A", "value": "1"}], "body": {"mode": "raw", "raw": "{\"n\":1}", "options": {"raw": {"language": "json"}}}}}
 ]}`

var importSamples = map[string]string{
	"postman": postmanSample,
	"insomnia": `{"_type":"export","__export_format":4,"resources":[
 {"_id":"wrk_1","_type":"workspace","name":"Ins"},
 {"_id":"fld_1","_type":"request_group","parentId":"wrk_1","name":"Users"},
 {"_id":"req_1","_type":"request","parentId":"fld_1","name":"List","method":"GET","url":"http://x/users","headers":[],"parameters":[],"body":{},"authentication":{}}]}`,
	"openapi": "openapi: 3.0.0\ninfo: {title: Pets, version: '1'}\nservers: [{url: 'http://x'}]\npaths:\n  /pets:\n    $ref: './pets.yaml'\n",
	"wsdl": `<?xml version="1.0"?>
<definitions xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:soap="http://schemas.xmlsoap.org/wsdl/soap/" xmlns:tns="urn:x" targetNamespace="urn:x" name="Calc">
 <message name="In"><part name="a" type="xsd:string"/></message>
 <portType name="P"><operation name="Add"><input message="tns:In"/></operation></portType>
 <binding name="B" type="tns:P"><soap:binding style="rpc" transport="http://schemas.xmlsoap.org/soap/http"/><operation name="Add"><soap:operation soapAction="urn:x#Add"/><input><soap:body use="literal"/></input></operation></binding>
 <service name="S"><port name="Pt" binding="tns:B"><soap:address location="http://x/soap"/></port></service>
</definitions>`,
}

func requestNames(root string) []string {
	var out []string
	for _, n := range collection.Load(root, collection.OpenCollection).Nodes {
		if !n.IsDir {
			out = append(out, n.Method+" "+n.Name)
		}
	}
	slices.Sort(out)
	return out
}

func TestImportFormats(t *testing.T) {
	want := map[string][]string{
		"postman":  {"DELETE get", "GET Get", "GET Kept", "POST Post", "PUT folder"},
		"insomnia": {"GET List"},
		"openapi":  {"GET List pets"},
		"wsdl":     {"POST Add"},
	}
	for kind, text := range importSamples {
		t.Run(kind, func(t *testing.T) {
			src := t.TempDir()
			ext := map[string]string{"wsdl": "wsdl", "openapi": "yaml"}[kind]
			if ext == "" {
				ext = "json" // Windows drops a trailing dot, so the name always needs one
			}
			file := filepath.Join(src, "in."+ext)
			os.WriteFile(file, []byte(text), 0o644)
			os.WriteFile(filepath.Join(src, "pets.yaml"), []byte("get:\n  summary: List pets\n  responses: {'200': {description: ok}}\n"), 0o644)
			parent := t.TempDir()
			got, err := Convert("import", map[string]any{"source": file, "parent": parent})
			if err != nil {
				t.Fatal(err)
			}
			if got.Kind != kind || filepath.Dir(got.Root) != parent {
				t.Fatalf("%+v", got)
			}
			if names := requestNames(got.Root); !slices.Equal(names, want[kind]) {
				t.Fatalf("requests = %q, issues %q", names, got.Issues)
			}
		})
	}
}

func TestImportRejectsUnknownAndKeepsNothing(t *testing.T) {
	src, parent := t.TempDir(), t.TempDir()
	file := filepath.Join(src, "x.json")
	os.WriteFile(file, []byte(`{"hello": 1}`), 0o644)
	_, err := Convert("import", map[string]any{"source": file, "parent": parent})
	if err == nil || !strings.Contains(err.Error(), "unrecognised") {
		t.Fatalf("err = %v", err)
	}
	if entries, _ := os.ReadDir(parent); len(entries) != 0 {
		t.Fatalf("left behind: %v", entries)
	}
}

func TestExportRoundTripAndRename(t *testing.T) {
	src, parent, out := t.TempDir(), t.TempDir(), t.TempDir()
	file := filepath.Join(src, "p.json")
	os.WriteFile(file, []byte(postmanSample), 0o644)
	first, err := Convert("import", map[string]any{"source": file, "parent": parent})
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(first.Root, "environments"), 0o755)
	os.WriteFile(filepath.Join(first.Root, "environments", "dev.yml"), []byte("variables:\n  - name: host\n    value: http://x\n"), 0o644)

	for _, format := range []string{"bruno", "postman"} {
		target := filepath.Join(out, format+".json")
		args := map[string]any{"root": first.Root, "format": format, "file": target}
		if _, err := Convert("export", args); err != nil {
			t.Fatal(format, err)
		}
		if _, err := Convert("export", args); err == nil {
			t.Fatal("must not overwrite without being told to")
		}
		b, _ := os.ReadFile(target)
		var v map[string]any
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		back, err := Convert("import", map[string]any{"source": target, "parent": parent})
		if err != nil {
			t.Fatal(format, err)
		}
		if got, want := requestNames(back.Root), requestNames(first.Root); !slices.Equal(got, want) {
			t.Errorf("%s round trip: %q, want %q", format, got, want)
		}
		if format == "bruno" {
			if c := collection.Load(back.Root, collection.OpenCollection); !slices.Equal(c.Envs, []string{"dev"}) {
				t.Errorf("environments = %v", c.Envs)
			}
		}
	}

	if _, err := Convert("rename", map[string]any{"root": first.Root, "name": `New "name": #1`}); err != nil {
		t.Fatal(err)
	}
	if name, _ := collection.NameOf(first.Root); name != `New "name": #1` {
		t.Errorf("name = %q", name)
	}
}
