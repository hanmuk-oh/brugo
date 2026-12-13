package engine

// Questions about the collection: completions, tags, the prepared request and the parsing of
// old file versions.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/hanmuk-oh/brugo/internal/engine/format"
	"github.com/hanmuk-oh/brugo/internal/engine/httpx"
	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

func init() {
	register("completions", filesCompletions)
	register("tags", filesTags)
	register("prepare", filesPrepare)
	register("gitParse", filesGitParse)
}

// The built-in {{$…}} functions, as in @usebruno/common's mockDataFunctions.
var filesMockFunctions = strings.Fields(`guid timestamp isoTimestamp randomUUID randomNanoId randomAlphaNumeric
randomBoolean randomInt randomColor randomHexColor randomAbbreviation randomIP randomIPV4 randomIPV6
randomMACAddress randomPassword randomLocale randomUserAgent randomProtocol randomSemver randomFirstName
randomLastName randomFullName randomNamePrefix randomNameSuffix randomJobArea randomJobDescriptor
randomJobTitle randomJobType randomPhoneNumber randomPhoneNumberExt randomCity randomStreetName
randomStreetAddress randomCountry randomCountryCode randomLatitude randomLongitude randomAvatarImage
randomImageUrl randomAbstractImage randomAnimalsImage randomBusinessImage randomCatsImage randomCityImage
randomFoodImage randomNightlifeImage randomFashionImage randomPeopleImage randomNatureImage
randomSportsImage randomTransportImage randomImageDataUri randomBankAccount randomBankAccountName
randomCreditCardMask randomBankAccountBic randomBankAccountIban randomTransactionType randomCurrencyCode
randomCurrencyName randomCurrencySymbol randomBitcoin randomCompanyName randomCompanySuffix randomBs
randomBsAdjective randomBsBuzz randomBsNoun randomCatchPhrase randomCatchPhraseAdjective
randomCatchPhraseDescriptor randomCatchPhraseNoun randomDatabaseColumn randomDatabaseType
randomDatabaseCollation randomDatabaseEngine randomDateFuture randomDatePast randomDateRecent
randomWeekday randomMonth randomDomainName randomDomainSuffix randomDomainWord randomEmail
randomExampleEmail randomUserName randomUrl randomFileName randomFileType randomFileExt
randomCommonFileName randomCommonFileType randomCommonFileExt randomFilePath randomDirectoryPath
randomMimeType randomPrice randomProduct randomProductAdjective randomProductMaterial randomProductName
randomDepartment randomNoun randomVerb randomIngverb randomAdjective randomWord randomWords randomPhrase
randomLoremWord randomLoremWords randomLoremSentence randomLoremSentences randomLoremParagraph
randomLoremParagraphs randomLoremText randomLoremSlug randomLoremLines`)

// filesParents are the folders above a request, nearest the root first.
func filesParents(root, rel string) []string {
	var out []string
	for d := path.Dir(rel); d != "." && d != "/" && d != ""; d = path.Dir(d) {
		if abs, err := filesIn(root, d); err == nil && abs != root {
			out = append(out, abs)
		}
	}
	slices.Reverse(out)
	return out
}

// filesCompletions is what `{{` can refer to at path, strongest first. A broken file must not
// take the whole list down, so failures to read are passed over.
func filesCompletions(s *Session, c *Call) (map[string]any, error) {
	var m struct{ Path string }
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	root, err := s.filesRoot()
	if err != nil {
		return nil, err
	}
	f := filesFormat(root)
	variables := []map[string]any{}
	seen := map[string]bool{"": true, "__name__": true}
	add := func(source, name string, value any, secret bool) {
		if seen[name] {
			return
		}
		seen[name] = true
		text := []rune(envText(value))
		variables = append(variables, map[string]any{"source": source, "name": name, "value": string(text[:min(len(text), 2000)]), "secret": secret})
	}
	addList := func(source string, list []model.KV) {
		for _, v := range list {
			if v.Enabled {
				add(source, v.Name, v.Value, false)
			}
		}
	}
	addMap := func(source, prefix string, vars map[string]any, secret map[string]bool) {
		names := make([]string, 0, len(vars))
		for k := range vars {
			names = append(names, k)
		}
		slices.Sort(names)
		for _, k := range names {
			add(source, prefix+k, vars[k], secret[k])
		}
	}
	s.mu.Lock()
	addMap("runtime", "", s.Runtime, nil)
	s.mu.Unlock()
	folders := filesParents(root, m.Path)
	for i := len(folders) - 1; i >= 0; i-- {
		if r, err := filesLoadFolder(folders[i], f); err == nil {
			addList("folder", r.Request.Vars.Req)
		}
	}
	// As a run merges them: an environment wins over the collection, which wins over the global one.
	if vars, secret, err := envActive(s); err == nil {
		addMap("env", "", vars, secret)
	}
	if _, r, err := filesLoadCollection(root); err == nil && r != nil {
		addList("collection", r.Request.Vars.Req)
	}
	if vars, secret, err := envGlobal(s); err == nil {
		addMap("global", "", vars, secret)
	}
	for k, v := range envDotEnv(root) {
		add(".env", "process.env."+k, v, false)
	}
	return map[string]any{"format": f, "variables": variables, "functions": filesMockFunctions}, nil
}

// ---- tags ----

var (
	filesBruMeta = regexp.MustCompile(`(?ms)^meta\s*\{(.*?)^\}`)
	filesBruTags = regexp.MustCompile(`(?s)\btags:\s*\[(.*?)\]`)
)

// filesFolderTags reads a folder's tags, which model.Root has no place for.
func filesFolderTags(dir string, f format.Format) []string {
	b, err := os.ReadFile(filepath.Join(dir, filesFolderFile(f)))
	if err != nil {
		return nil
	}
	var tags []string
	if f == format.YML {
		var doc struct{ Info struct{ Tags []string } }
		if yaml.Unmarshal(b, &doc) == nil {
			tags = doc.Info.Tags
		}
	} else if meta := filesBruMeta.FindSubmatch(b); meta != nil {
		if list := filesBruTags.FindSubmatch(meta[1]); list != nil {
			tags = strings.FieldsFunc(string(list[1]), func(r rune) bool { return r == '\n' || r == '\r' || r == ',' })
		}
	}
	return tags
}

func filesAddTags(list []string, more []string) []string {
	for _, t := range more {
		if t = strings.TrimSpace(t); t != "" && !slices.Contains(list, t) {
			list = append(list, t)
		}
	}
	return list
}

// filesTags lists the tags of each request: its own plus its folders'.
func filesTags(s *Session, _ *Call) (map[string]any, error) {
	root, err := s.filesRoot()
	if err != nil {
		return nil, err
	}
	f := filesFormat(root)
	out := map[string][]string{}
	var walk func(dir string, inherited []string) error
	walk = func(dir string, inherited []string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			n, p := e.Name(), filepath.Join(dir, e.Name())
			switch {
			case e.IsDir():
				if n == "node_modules" || n == ".git" || (dir == root && n == "environments") {
					continue
				}
				if err := walk(p, filesAddTags(filesAddTags(nil, filesFolderTags(p, f)), inherited)); err != nil && !errors.Is(err, fs.ErrPermission) {
					return err
				}
			case filesIsRequest(n, f):
				it, err := filesLoadItem(p, f)
				if err != nil {
					continue
				}
				if list := filesAddTags(filesAddTags(nil, it.Tags), inherited); len(list) > 0 {
					out[filesRel(root, p)] = list
				}
			}
		}
		return nil
	}
	if err := walk(root, nil); err != nil {
		return nil, err
	}
	return map[string]any{"tags": out}, nil
}

// ---- the request as a run would send it ----

func filesEnabledVars(list []model.KV) map[string]any {
	out := map[string]any{}
	for _, v := range list {
		if v.Enabled && v.Name != "" {
			out[v.Name] = v.Value
		}
	}
	return out
}

// filesPrepare answers with a request with its inherited headers and auth and its variables
// filled in, without sending it. Used to generate code.
func filesPrepare(s *Session, c *Call) (map[string]any, error) {
	root, abs, f, err := filesTarget(s, c, "path")
	if err != nil {
		return nil, err
	}
	it, err := filesLoadItem(abs, f)
	if err != nil {
		return nil, fmt.Errorf("not a request: %w", err)
	}
	_, coll, err := filesLoadCollection(root)
	if err != nil {
		return nil, err
	}
	if coll == nil {
		coll = &model.Root{}
	}
	headers := []model.KV{}
	addHeaders := func(list []model.KV) {
		for _, h := range list {
			if !h.Enabled {
				continue
			}
			if i := slices.IndexFunc(headers, func(o model.KV) bool { return o.Name == h.Name }); i >= 0 {
				headers[i] = h
			} else {
				headers = append(headers, h)
			}
		}
	}
	addHeaders(coll.Request.Headers)
	auth := coll.Request.Auth
	folderVars := map[string]any{}
	for _, dir := range filesParents(root, filesRel(root, abs)) {
		r, err := filesLoadFolder(dir, f)
		if err != nil {
			return nil, err
		}
		addHeaders(r.Request.Headers)
		for k, v := range filesEnabledVars(r.Request.Vars.Req) {
			folderVars[k] = v
		}
		if m := r.Request.Auth.Mode; m != "" && m != "none" && m != "inherit" {
			auth = r.Request.Auth
		}
	}
	addHeaders(it.Request.Headers)
	req := it.Request
	req.Headers = headers
	if req.Auth.Mode == "inherit" {
		req.Auth = auth
		if req.Auth.Mode == "" {
			req.Auth.Mode = "none"
		}
	}
	env, _, err := envActive(s)
	if err != nil {
		return nil, err
	}
	global, _, err := envGlobal(s)
	if err != nil {
		return nil, err
	}
	scopes := &model.Scopes{
		Process: envProcess(root), Global: global, Collection: filesEnabledVars(coll.Request.Vars.Req),
		Env: env, Folder: folderVars, Request: filesEnabledVars(req.Vars.Req), Runtime: map[string]any{},
	}
	s.mu.Lock()
	for k, v := range s.Runtime {
		scopes.Runtime[k] = v
	}
	s.mu.Unlock()
	// A request with no URL yet still has code to generate.
	empty := strings.TrimSpace(scopes.Interpolate(req.URL)) == ""
	shown := req
	if empty {
		shown.URL = "http://empty.invalid"
	}
	built, err := httpx.Build(&shown, scopes, root)
	if err == nil && empty {
		built.URL = ""
	}
	if err != nil {
		return nil, err
	}
	sent := map[string]any{}
	for _, h := range built.Headers {
		sent[h.Name] = h.Value
	}
	var data any = string(built.Body)
	switch req.Body.Mode {
	case "multipartForm": // the fields, not the encoded parts
		fields := []model.KV{}
		for _, p := range req.Body.MultipartForm {
			if p.Enabled {
				p.Name = scopes.Interpolate(p.Name)
				if v, ok := p.Value.(string); ok {
					p.Value = scopes.Interpolate(v)
				}
				fields = append(fields, p)
			}
		}
		data = fields
	case "file": // name the file instead of dumping it
		for _, file := range req.Body.File {
			if file.Selected {
				data = "<contents of " + file.FilePath + ">"
				break
			}
		}
	}
	return map[string]any{"request": map[string]any{
		"method": built.Method, "url": built.URL, "headers": sent, "data": data, "mode": req.Body.Mode,
	}}, nil
}

// ---- parsing file versions for the Git diff ----

func filesParseVersion(kind string, f format.Format, text []byte) (any, error) {
	switch kind {
	case "request":
		it, err := format.ParseRequest(text, f)
		if err != nil {
			return nil, err
		}
		return filesItemJSON(it)
	case "folder":
		return format.ParseFolder(text, f)
	case "collection":
		config, root, err := format.ParseCollection(text, f)
		if err != nil || f != format.YML {
			return root, err
		}
		return map[string]any{"collectionRoot": root, "brunoConfig": config}, nil
	case "environment":
		return format.ParseEnvironment(text, f)
	}
	return nil, fmt.Errorf("unknown kind of file: %s", kind)
}

func filesGitParse(_ *Session, c *Call) (map[string]any, error) {
	var m struct {
		Files []struct {
			Kind, Text string
			Format     format.Format
		}
	}
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	docs := []map[string]any{}
	for _, file := range m.Files {
		doc, err := filesParseVersion(file.Kind, file.Format, []byte(strings.ReplaceAll(file.Text, "\r\n", "\n")))
		if err != nil {
			text := []rune(err.Error())
			docs = append(docs, map[string]any{"error": string(text[:min(len(text), 300)])})
			continue
		}
		docs = append(docs, map[string]any{"doc": doc})
	}
	return map[string]any{"docs": docs}, nil
}
