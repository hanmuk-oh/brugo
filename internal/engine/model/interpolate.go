package model

import (
	"bytes"
	crand "crypto/rand"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Lookup finds a variable by name in the order of precedence.
func (s *Scopes) Lookup(name string) (any, bool) {
	for _, m := range []map[string]any{s.Runtime, s.Request, s.Folder, s.Env, s.Collection, s.Global} {
		if v, ok := m[name]; ok {
			return v, true
		}
	}
	return nil, false
}

var (
	dynamicPattern = regexp.MustCompile(`\{\{\$(\w+)\}\}`)
	varPattern     = regexp.MustCompile(`\{\{([^}]+)\}\}`)
)

// Interpolate replaces {{name}}, {{process.env.X}} and dynamic {{$name}} in s, as Bruno does:
// values may name further variables, names may be dotted paths into objects, and what is not
// known stays as written.
func (s *Scopes) Interpolate(text string) string { return s.interpolate(text, false) }

// InterpolateJSON is Interpolate for JSON text: generated values are escaped for a string.
func (s *Scopes) InterpolateJSON(text string) string { return s.interpolate(text, true) }

// Expansion stops here, so that variables that double each other can't use all the memory.
const maxExpanded = 64 << 20

type expansion struct {
	s      *Scopes
	escape bool
	open   map[string]bool // names being expanded, against cycles
	done   map[string]string
	size   int
}

func (s *Scopes) interpolate(text string, escape bool) string {
	if !strings.Contains(text, "{{") {
		return text
	}
	if s == nil {
		s = &Scopes{}
	}
	e := &expansion{s: s, escape: escape, open: map[string]bool{}, done: map[string]string{}}
	return e.expand(text)
}

func (e *expansion) dynamics(text string) string {
	return dynamicPattern.ReplaceAllStringFunc(text, func(m string) string {
		gen, ok := dynamics[m[3:len(m)-2]]
		if !ok {
			return m
		}
		v := gen()
		if e.escape {
			b := marshal(v)
			v = b[1 : len(b)-1]
		}
		return v
	})
}

func (e *expansion) expand(text string) string {
	return varPattern.ReplaceAllStringFunc(e.dynamics(text), func(m string) string {
		if v, ok := e.done[m]; ok {
			return e.count(m, v)
		}
		name := m[2 : len(m)-2]
		if e.open[name] {
			return m
		}
		v, ok := e.value(name)
		if !ok {
			return m
		}
		out := stringify(v)
		if strings.Contains(out, "{{") {
			e.open[name] = true
			out = e.expand(out)
			delete(e.open, name)
		}
		e.done[m] = out
		return e.count(m, out)
	})
}

func (e *expansion) count(match, v string) string {
	if e.size+len(v) > maxExpanded {
		return match
	}
	e.size += len(v)
	return v
}

// value looks a name up as lodash's get does: the whole name first, then as a path.
func (e *expansion) value(name string) (any, bool) {
	if env, ok := strings.CutPrefix(name, "process.env."); ok {
		if v, ok := e.s.Process[env]; ok {
			return v, true
		}
		return nil, false
	}
	if v, ok := e.s.Lookup(name); ok {
		return v, true
	}
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == '.' || r == '[' || r == ']' })
	if len(parts) < 2 {
		return nil, false
	}
	v, ok := e.s.Lookup(parts[0])
	for _, p := range parts[1:] {
		if !ok {
			return nil, false
		}
		p = strings.Trim(p, `"'`)
		switch c := v.(type) {
		case map[string]any:
			v, ok = c[p]
		case []any:
			i, err := strconv.Atoi(p)
			switch {
			case p == "length":
				v = len(c)
			case err == nil && i >= 0 && i < len(c):
				v = c[i]
			default:
				ok = false
			}
		default:
			ok = false
		}
	}
	return v, ok
}

// stringify writes a value the way JavaScript would put it into a string.
func stringify(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return "null"
	case float64:
		if a := math.Abs(x); a != 0 && (a >= 1e21 || a < 1e-6) {
			return strconv.FormatFloat(x, 'g', -1, 64)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool, int, int64:
		return fmt.Sprint(x)
	}
	return marshal(v)
}

func marshal(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return fmt.Sprint(v)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// DynamicNames lists the {{$name}} functions there are.
func DynamicNames() []string {
	out := make([]string, 0, len(dynamics))
	for name := range dynamics {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func pick(list string) string {
	f := strings.Split(list, "|")
	return f[rand.IntN(len(f))]
}

func from(list string) func() string { return func() string { return pick(list) } }

func chars(set string, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = set[rand.IntN(len(set))]
	}
	return string(b)
}

const (
	lower    = "abcdefghijklmnopqrstuvwxyz"
	alnum    = lower + "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	digits   = "0123456789"
	hexChars = "0123456789abcdef"
)

const (
	firstNames = "James|Mary|Robert|Jennifer|Michael|Linda|David|Susan|Daniel|Karen|Olivia|Noah|Emma|Liam|Ava|Lucas"
	lastNames  = "Smith|Johnson|Williams|Brown|Jones|Garcia|Miller|Davis|Wilson|Taylor|Lee|Martin|Clark|Young"
	cities     = "Auckland|London|Paris|Tokyo|Seoul|Berlin|Toronto|Sydney|Madrid|Boston|Dublin|Oslo"
	countries  = "New Zealand|Australia|Canada|France|Germany|Japan|Korea|Spain|Ireland|Norway|Brazil|India"
	streets    = "Main Street|Oak Avenue|Park Road|Cedar Lane|Hill Street|Lake Drive|Church Road"
	companies  = "Acme|Globex|Initech|Umbrella|Hooli|Stark|Wayne|Wonka|Soylent|Tyrell"
	words      = "lorem|ipsum|dolor|sit|amet|consectetur|adipiscing|elit|sed|eiusmod|tempor|labore|magna|aliqua|enim|minim"
	nouns      = "driver|protocol|bandwidth|panel|microchip|program|port|card|array|interface|system|sensor|firewall|pixel"
	verbs      = "back up|bypass|hack|override|compress|copy|navigate|index|connect|generate|parse|calculate|synthesize"
	adjectives = "auxiliary|primary|back-end|digital|open-source|virtual|cross-platform|redundant|online|neural|wireless"
	products   = "Chair|Car|Computer|Keyboard|Mouse|Bike|Ball|Gloves|Pants|Shirt|Table|Shoes|Hat|Soap"
	materials  = "Steel|Wooden|Concrete|Plastic|Cotton|Granite|Rubber|Metal|Soft|Fresh|Frozen"
)

func first() string  { return pick(firstNames) }
func last() string   { return pick(lastNames) }
func word() string   { return pick(words) }
func domain() string { return word() + "." + pick("com|net|org|info|io") }
func userName() string {
	return strings.ToLower(first()) + pick(".|_") + strings.ToLower(last()) + strconv.Itoa(rand.IntN(100))
}

func wordList(n int) string {
	w := make([]string, n)
	for i := range w {
		w[i] = word()
	}
	return strings.Join(w, " ")
}

func sentence() string {
	s := wordList(4 + rand.IntN(8))
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

func sentences(n int, sep string) string {
	s := make([]string, n)
	for i := range s {
		s[i] = sentence()
	}
	return strings.Join(s, sep)
}

func uuid() string {
	var b [16]byte
	crand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func isoTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func ipv4() string {
	return fmt.Sprintf("%d.%d.%d.%d", 1+rand.IntN(254), rand.IntN(256), rand.IntN(256), 1+rand.IntN(254))
}

var days = 24 * time.Hour

var dynamics = map[string]func() string{
	"guid":               uuid,
	"randomUUID":         uuid,
	"timestamp":          func() string { return strconv.FormatInt(time.Now().Unix(), 10) },
	"isoTimestamp":       func() string { return isoTime(time.Now()) },
	"randomNanoId":       func() string { return chars(alnum+"_-", 21) },
	"randomAlphaNumeric": func() string { return chars(alnum, 1) },
	"randomBoolean":      from("true|false"),
	"randomInt":          func() string { return strconv.Itoa(rand.IntN(1001)) },
	"randomColor":        from("red|green|blue|yellow|purple|orange|black|white|pink|teal|cyan|magenta"),
	"randomHexColor":     func() string { return "#" + chars(hexChars, 6) },
	"randomAbbreviation": from("TCP|HTTP|SDD|RAM|GB|CSS|SSL|AGP|SQL|FTP|PCI|AI|ADP|RSS|XML|EXE|COM|HDD|THX|SMTP|SMS|USB|PNG"),
	"randomIP":           ipv4,
	"randomIPV4":         ipv4,
	"randomIPV6": func() string {
		g := make([]string, 8)
		for i := range g {
			g[i] = chars(hexChars, 4)
		}
		return strings.Join(g, ":")
	},
	"randomMACAddress": func() string {
		g := make([]string, 6)
		for i := range g {
			g[i] = chars(hexChars, 2)
		}
		return strings.Join(g, ":")
	},
	"randomPassword": func() string { return chars(alnum, 15) },
	"randomLocale":   from("NZ|AU|US|GB|FR|DE|JP|KR|ES|IT|BR|IN"),
	"randomUserAgent": from("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36|" +
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15|" +
		"Mozilla/5.0 (X11; Linux x86_64; rv:121.0) Gecko/20100101 Firefox/121.0"),
	"randomProtocol":      from("http|https"),
	"randomSemver":        func() string { return fmt.Sprintf("%d.%d.%d", rand.IntN(10), rand.IntN(10), rand.IntN(10)) },
	"randomFirstName":     first,
	"randomLastName":      last,
	"randomFullName":      func() string { return first() + " " + last() },
	"randomNamePrefix":    from("Mr.|Mrs.|Ms.|Miss|Dr."),
	"randomNameSuffix":    from("Jr.|Sr.|I|II|III|IV|MD|DDS|PhD|DVM"),
	"randomJobArea":       from("Data|Marketing|Security|Research|Program|Quality|Group|Operations"),
	"randomJobDescriptor": from("Lead|Senior|Direct|Corporate|Dynamic|Future|Product|Global"),
	"randomJobTitle": func() string {
		return pick("Lead|Senior|Product") + " " + pick("Data|Security|Research") + " " + pick("Engineer|Analyst|Manager")
	},
	"randomJobType":     from("Supervisor|Associate|Executive|Officer|Manager|Engineer|Specialist|Director"),
	"randomPhoneNumber": func() string { return chars(digits, 3) + "-" + chars(digits, 3) + "-" + chars(digits, 4) },
	"randomPhoneNumberExt": func() string {
		return chars(digits, 3) + "-" + chars(digits, 3) + "-" + chars(digits, 4) + " x" + chars(digits, 3)
	},
	"randomCity":            from(cities),
	"randomStreetName":      from(streets),
	"randomStreetAddress":   func() string { return strconv.Itoa(1+rand.IntN(999)) + " " + pick(streets) },
	"randomCountry":         from(countries),
	"randomCountryCode":     from("NZ|AU|US|GB|FR|DE|JP|KR|ES|IT|BR|IN"),
	"randomLatitude":        func() string { return strconv.FormatFloat(rand.Float64()*180-90, 'f', 4, 64) },
	"randomLongitude":       func() string { return strconv.FormatFloat(rand.Float64()*360-180, 'f', 4, 64) },
	"randomImageUrl":        func() string { return "https://picsum.photos/seed/" + chars(alnum, 8) + "/640/480" },
	"randomAvatarImage":     func() string { return "https://avatars.githubusercontent.com/u/" + chars(digits, 8) },
	"randomBankAccount":     func() string { return chars(digits, 8) },
	"randomBankAccountName": from("Checking Account|Savings Account|Money Market Account|Investment Account|Credit Card Account"),
	"randomTransactionType": from("deposit|withdrawal|payment|invoice"),
	"randomCurrencyCode":    from("NZD|AUD|USD|GBP|EUR|JPY|KRW|CHF|CAD"),
	"randomCurrencyName":    from("New Zealand Dollar|US Dollar|Euro|Yen|Won|Pound Sterling|Swiss Franc"),
	"randomCurrencySymbol":  from("$|€|£|¥|₩"),
	"randomCompanyName":     from(companies),
	"randomCompanySuffix":   from("Inc|LLC|Group|Ltd"),
	"randomNoun":            from(nouns),
	"randomVerb":            from(verbs),
	"randomIngverb":         from("backing up|bypassing|hacking|overriding|compressing|copying|indexing|connecting|parsing"),
	"randomAdjective":       from(adjectives),
	"randomWord":            from(nouns),
	"randomWords":           func() string { return wordList(3) },
	"randomPhrase": func() string {
		return "We need to " + pick(verbs) + " the " + pick(adjectives) + " " + pick(nouns) + "!"
	},
	"randomLoremWord":        word,
	"randomLoremWords":       func() string { return wordList(3) },
	"randomLoremSentence":    sentence,
	"randomLoremSentences":   func() string { return sentences(3, " ") },
	"randomLoremParagraph":   func() string { return sentences(4, " ") },
	"randomLoremParagraphs":  func() string { return sentences(3, " ") + "\n" + sentences(3, " ") + "\n" + sentences(3, " ") },
	"randomLoremText":        func() string { return sentences(5, " ") },
	"randomLoremSlug":        func() string { return word() + "-" + word() + "-" + word() },
	"randomLoremLines":       func() string { return sentences(3, "\n") },
	"randomDateFuture":       func() string { return isoTime(time.Now().Add(days + rand.N(364*days))) },
	"randomDatePast":         func() string { return isoTime(time.Now().Add(-days - rand.N(364*days))) },
	"randomDateRecent":       func() string { return isoTime(time.Now().Add(-rand.N(days))) },
	"randomWeekday":          from("Monday|Tuesday|Wednesday|Thursday|Friday|Saturday|Sunday"),
	"randomMonth":            from("January|February|March|April|May|June|July|August|September|October|November|December"),
	"randomDomainName":       domain,
	"randomDomainSuffix":     from("com|net|org|info|io"),
	"randomDomainWord":       word,
	"randomEmail":            func() string { return userName() + "@" + domain() },
	"randomExampleEmail":     func() string { return userName() + "@example." + pick("com|net|org") },
	"randomUserName":         userName,
	"randomUrl":              func() string { return "https://" + domain() },
	"randomFileName":         func() string { return word() + "." + pick("txt|pdf|png|jpg|json|csv") },
	"randomFileType":         from("application|audio|image|text|video"),
	"randomFileExt":          from("txt|pdf|png|jpg|json|csv|mp4|zip"),
	"randomCommonFileName":   func() string { return word() + "." + pick("pdf|png|jpg|html|mp3|mp4") },
	"randomCommonFileType":   from("application|audio|image|text|video"),
	"randomCommonFileExt":    from("pdf|png|jpg|html|mp3|mp4|gif"),
	"randomFilePath":         func() string { return "/usr/share/" + word() + "." + pick("txt|pdf|png") },
	"randomDirectoryPath":    func() string { return "/usr/" + pick("share|local|lib") + "/" + word() },
	"randomMimeType":         from("application/json|application/pdf|image/png|image/jpeg|text/html|text/plain|video/mp4"),
	"randomPrice":            func() string { return fmt.Sprintf("%d.%02d", 1+rand.IntN(999), rand.IntN(100)) },
	"randomProduct":          from(products),
	"randomProductAdjective": from("Ergonomic|Rustic|Sleek|Practical|Handmade|Refined|Generic|Small|Fantastic"),
	"randomProductMaterial":  from(materials),
	"randomProductName":      func() string { return pick("Ergonomic|Rustic|Sleek") + " " + pick(materials) + " " + pick(products) },
	"randomDepartment":       from("Books|Movies|Music|Games|Electronics|Home|Garden|Tools|Toys|Sports|Beauty|Health"),
}
