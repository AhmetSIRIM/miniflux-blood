package main

import (
	"fmt"
	"slices"
	"strings"
)

// treeCase has selectors for a document. If there is an Inside, the first element that it finds gets what Fragment has in it.
type treeCase struct {
	HTML      string   `json:"html"`
	Scripts   bool     `json:"runs_scripts"`
	Inside    string   `json:"inside"`
	Fragment  string   `json:"fragment"`
	Selectors []string `json:"selectors"`
}

// treeResult has the document as HTML, and for each selector the numbers of what it finds, or -1 if it cannot be read.
type treeResult struct {
	HTML  string  `json:"html"`
	Found [][]int `json:"found"`
}

// compareTrees reads documents that are made up with both programs, and looks for elements in them.
func compareTrees(ours, theirs string, random ruleRandom) (int, error) {
	cases := make([]treeCase, 0, 60_000)
	for range cap(cases) {
		cases = append(cases, random.treeCase())
	}
	expected, err := answersOf[treeResult](theirs, "trees", cases, timeForMany)
	if err != nil {
		return 0, err
	}
	actual, err := answersOf[treeResult](ours, "trees", cases, timeForMany)
	if err != nil {
		return 0, err
	}
	selectors, refused, finds, different := 0, 0, 0, 0
	for i, given := range cases {
		line := ""
		if expected[i].HTML != actual[i].HTML {
			line = fmt.Sprintf("Go %q\n  ours %q", expected[i].HTML, actual[i].HTML)
		}
		for at, found := range expected[i].Found {
			selectors++
			if slices.Equal(found, []int{-1}) {
				refused++
			} else if len(found) > 0 {
				finds++
			}
			if line == "" && (at >= len(actual[i].Found) || !slices.Equal(found, actual[i].Found[at])) {
				line = fmt.Sprintf("selector %q: Go %v, ours %v", given.Selectors[at], found, actual[i].Found[at:])
			}
		}
		if line != "" {
			different++
			if different <= 20 {
				fmt.Printf("%q, scripts %t, %q in %s\n  %s\n", given.HTML, given.Scripts, given.Fragment, given.Inside, line)
			}
		}
	}
	fmt.Printf("%d documents with %d selectors, %d refused by Go and %d that find something, %d differ\n", len(cases), selectors, refused, finds, different)
	return different, nil
}

var (
	// Those at the start come most often, because rules are about them.
	elements = []string{
		"p", "div", "a", "img", "span", "figure", "iframe", "noscript", "b", "i", "ul", "li", "table", "tr", "td", "h1", "h2", "section", "br", "hr",
		"html", "head", "body", "title", "base", "link", "meta", "style", "script", "template", "frameset", "frame", "noframes", "noembed", "address", "article", "aside", "blockquote", "button", "center", "details", "dl", "dt", "dd",
		"fieldset", "legend", "figcaption", "form", "input", "textarea", "select", "option", "optgroup", "menuitem", "label", "h6", "pre", "listing", "plaintext", "xmp", "nobr", "em", "strong", "font", "u", "s", "small", "code", "tt",
		"applet", "object", "marquee", "area", "embed", "wbr", "image", "param", "source", "track", "col", "colgroup", "caption", "tbody", "thead", "tfoot", "th", "ruby", "rb", "rp", "rt", "rtc", "ol", "summary", "main", "video", "audio", "picture",
		"math", "svg", "mi", "mo", "mn", "ms", "mtext", "annotation-xml", "mglyph", "malignmark", "foreignobject", "desc", "clippath", "lineargradient", "circle", "x-y", "Ünknown", "basefont", "bgsound", "keygen", "isindex",
	}
	attributePieces = []string{
		`class="a"`, `class="a b"`, `class=" b\tc a"`, `id=x`, `id="y"`, `href="https://site.example/a"`, `href="/b.pdf"`, `HREF='C'`, `src="a.jpg"`, `title="A & B"`, `title='"'`, `title=""`, `lang=en`, `lang="EN-gb"`, `lang="tr"`, `disabled`, `checked`, `selected`,
		`type=checkbox`, `type=RADIO`, `type=hidden`, `data-src="é"`, `data-src="É ſ"`, `a=1 a=2`, `style="color: red"`, `xlink:href="#x"`, `xml:lang="en"`, `viewbox="0 0 1 1"`, `definitionurl=x`, `encoding="text/html"`, `color=red`, `alt`, `=x`, `"`, `title="a>b<c"`, `title=&amp;&lt;`, "title=\"a\r\nb\"", "x\x00y=\"\x00\"", `title="&#x27;'"`, `title="  "`,
	}
	contentPieces = []string{
		"text", "Text", " ", "\n", "  \n ", "a b", "é", "ÉCOLE", "İ", "&amp;", "&lt;b&gt;", "&eacute", "&#0;", "\x00", "<", "</", "<>", "a<b", "&", "<!-- c -->", "<!---->", "<!-->", "<!--->", "<!-- a > b & c --!>", "<!--a--!b-->", "<!--a-", "<!-- -- -->", "<!--a--!->", "<!x>", "<?php ?>", "</ x>", "<![CDATA[a<b]]>", "<![CDATA[",
		"<!DOCTYPE html>", "\n\n", "\r\n", "https://a.example/?b=1&c=2", "\u00a0", "\u3000", "K", "\u212a", "0", "]]>", "<!--\x00-->", "<!-- \r\n&amp; -->",
	}
	starts = []string{
		"", "", "", "", "<!DOCTYPE html>", "<!doctype html><html>", "<!DOCTYPE html PUBLIC \"-//W3C//DTD HTML 4.01 Transitional//EN\">", "<!DOCTYPE html PUBLIC \"-//W3C//DTD XHTML 1.0 Transitional//EN\" \"http://www.w3.org/TR/xhtml1/DTD/xhtml1-transitional.dtd\">",
		"<!DOCTYPE html PUBLIC \"-//W3C//DTD HTML 4.01 Frameset//EN\" \"x\">", "<!DOCTYPE html PUBLIC \"-//W3C//DTD HTML 3.2//EN\" \"\">", "<!DOCTYPE html SYSTEM \"about:legacy-compat\">", "<!DOCTYPE html SYSTEM 'http://www.ibm.com/data/dtd/v11/ibmxhtml1-transitional.dtd'>", "<!DOCTYPE>", "<!DOCTYPE html x>", "<!DOCTYPE html PUBLIC>", "<!DOCTYPE html public 'html' ''>", "<!DOCTYPE svg>", "<!DOCTYPE HTML  >",
		" <!-- x --><!DOCTYPE html><!-- y --><html lang=en><!-- z --><head><title>t</title></head><!-- v --><body class=a>", "<html><head><noscript><link rel=x><p>", "<head></head><noscript><style>", "<html a=1><html a=2 b=3>",
	}
)

func (r ruleRandom) treeCase() treeCase {
	result := treeCase{HTML: r.pick(starts...) + r.markup(r.IntN([]int{6, 12, 40}[r.IntN(3)])), Scripts: r.IntN(3) > 0}
	if r.IntN(4) == 0 {
		result.Inside, result.Fragment = r.pick("body", "body", "*", "div", "p", "head", "html", "table", "tr", "select", "form", "noscript", "svg", "math", "figure", "template", "textarea", "title", "svg *", "math *"), r.markup(r.IntN(12))
	}
	for range 4 {
		selector := r.selector(3)
		if r.IntN(12) == 0 {
			selector = r.damagedSelector(selector)
		}
		result.Selectors = append(result.Selectors, selector)
	}
	return result
}

// markup writes tags that are closed in the right order most of the time.
func (r ruleRandom) markup(pieces int) string {
	var out strings.Builder
	var open []string
	for range pieces {
		switch kind := r.IntN(20); {
		case kind < 9:
			name := r.element()
			out.WriteString("<" + name)
			for range r.IntN(3) {
				out.WriteString(r.pick(" ", " ", "\n", "/") + r.pick(attributePieces...))
			}
			out.WriteString(r.pick("", "", "", "", "", "/", " ") + ">")
			open = append(open, name)
		case kind < 14:
			if len(open) > 0 {
				out.WriteString("</" + open[len(open)-1] + ">")
				open = open[:len(open)-1]
			}
		case kind == 14:
			out.WriteString("</" + r.element() + ">")
		default:
			out.WriteString(r.pick(contentPieces...))
		}
	}
	if r.IntN(3) == 0 {
		for _, name := range slices.Backward(open) {
			out.WriteString("</" + name + ">")
		}
	}
	return out.String()
}

func (r ruleRandom) element() string {
	if r.IntN(2) == 0 {
		return elements[r.IntN(20)]
	}
	return r.pick(elements...)
}

func (r ruleRandom) selector(depth int) string {
	parts := []string{r.chain(depth)}
	for r.IntN(5) == 0 {
		parts = append(parts, r.chain(depth))
	}
	return strings.Join(parts, r.pick(",", ", "))
}

func (r ruleRandom) chain(depth int) string {
	chain := r.conditions(depth)
	for r.IntN(3) == 0 {
		chain += r.pick(" ", " ", ">", " > ", "+", " + ", "~", " ~ ", " /* x */ ") + r.conditions(depth)
	}
	return chain
}

func (r ruleRandom) conditions(depth int) string {
	out := r.pick("", "", "*", "*|*") + ""
	if r.IntN(2) == 0 {
		out = strings.ReplaceAll(r.element(), "Ü", "ü")
	}
	for out == "" || r.IntN(3) == 0 {
		out += r.condition(depth)
	}
	return out
}

func (r ruleRandom) condition(depth int) string {
	switch kind := r.IntN(24); {
	case kind < 3:
		return r.pick("#x", "#y", ".a", ".b", ".c", `.\61`, ".d")
	case kind < 9:
		name := r.pick("class", "id", "href", "src", "title", "lang", "data-src", "a", "type", "alt", "style", "viewBox", "viewbox", "HREF", "xlink\\:href", "disabled", "x", "color")
		if r.IntN(4) == 0 {
			return "[" + name + "]"
		}
		value := r.pick(`"a"`, "a", `"a b"`, "'https://site.example/a'", `"https"`, `".pdf"`, `"é"`, `"É S"`, `"e"`, `""`, `" "`, "b", "en", `"EN"`, "red", `"A & B"`, `"\62 "`, `"\`+"\n"+`a"`, "checkbox", "'1'", `"\ff"`, `"\000000"`, `"\0"`)
		operator := r.pick("=", "!=", "~=", "|=", "^=", "$=", "*=", "#=")
		if operator == "#=" {
			value = r.pick("^a", "a|b", "(?i)É", "[a-c]$", "", ".", "^$", `\d`, "(")
		}
		return "[" + name + operator + value + r.pick("", "", " i", "i", " I ") + "]"
	case kind < 13:
		return ":" + r.pick("first-child", "last-child", "first-of-type", "last-of-type", "only-child", "only-of-type", "empty", "root", "link", "input", "enabled", "disabled", "checked", "visited", "hover", "target")
	case kind < 16:
		return ":nth-" + r.pick("child", "last-child", "of-type", "last-of-type") + "(" + r.pick("odd", "even", "1", "2", "3", "n", "2n", "2n+1", "-n+2", "-2n+3", "3n-1", "+n+2", "-1", "0", "0n+1", " n + 1 ", "-n", "-n-1", "9223372036854775807n+1", "-n+9223372036854775807", "n-9223372036854775807", "+3n - 2") + ")"
	case kind < 19:
		text := r.pick("text", "TEXT", "a", `"a b"`, `""`, "é", `"école"`, `"i"`, "k", `"<"`, `"textt"`, `"0"`, `"&"`)
		pattern := r.pick("^text", "(?i)TEXT", "a.b", "^$", "", "é|É", `^\s+$`, "text$", "[a-z]+", "(?s)x.*y")
		return r.pick(":contains("+text+")", ":contains("+text+")", ":containsOwn("+text+")", ":matches("+pattern+")", ":matchesOwn("+pattern+")")
	case kind == 19:
		return ":lang(" + r.pick("en", "EN", "tr", "e", "en-gb") + ")"
	case depth <= 0:
		return ":empty"
	case kind < 22:
		return ":not(" + r.selector(depth-1) + ")"
	default:
		return r.pick(":has(", ":has(", ":haschild(") + r.selector(depth-1) + ")"
	}
}

// damagedSelector changes single bytes, mostly to ones that have a meaning.
func (r ruleRandom) damagedSelector(selector string) string {
	at, special := r.IntN(len(selector)), r.pick("(", ")", "[", "]", ":", ",", ">", "+", "~", "*", "|", "\\", `"`, "'", "#", ".", "=", " ", "-", "1", "n", "é", "/*", "*/", "\n")
	switch r.IntN(3) {
	case 0:
		return selector[:at] + selector[at+1:]
	case 1:
		return selector[:at] + special + selector[at:]
	default:
		return selector[:at] + special + selector[at+1:]
	}
}
