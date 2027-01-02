package main

import (
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
)

var (
	// Each rule that changes trees has pieces of its own, so that it finds something.
	contentRules = map[string][]string{
		"add_image_title":                          {`<img src=a title="b">`, `<img src="&amp;" title="<b>" alt="c">`, "<img src=a title=\"b\r\nc\">", `<img title=b>`, `<svg><img src=a title=b><b>`},
		"add_mailto_subject":                       {`<a href="mailto:a@b?subject=x%20y+z">m</a>`, `<a href="mailto:a?SUBJECT=x">`, `<a href="mailto:%zz?subject=x">`, `<a href="mailto:a?subject=%3Cb%3E&subject=c">`, `<a href="mailto:a?a=b;subject=c&subject=">`, `<svg><a href="mailto:?subject=%0D%0Aa">`},
		"add_dynamic_image":                        {`<img data-src=a>`, `<img src=b data-orig=c data-url=d>`, `<div data-src="a" alt=b>c</div>`, `<div data-srcset="a 1x" data-380src=b>c</div>`, `<img data-srcset=c srcset=d>`, `<img data-original=a data-src=b>`, `<img data-380src=a data-url=b data-2000src=c data-orig-file=d data-large-file=e data-medium-file=f>`, `<noscript>a<b><img></b></noscript><p>`, `<noscript><img src=a></noscript>`, `<noscript><p><img src=a>b</p></noscript>`, `<noscript><img><img></noscript>`, `<div><noscript>`, `<div data-src=a><div data-src=b><img data-src=c></div></div>`},
		"add_dynamic_iframe":                       {`<iframe data-src=a>b</iframe>`, `<iframe src=b data-lazy-src=c></iframe>`, `<iframe></iframe>`, `<iframe data-original="&quot;" data-src=c></iframe>`},
		"add_youtube_video":                        {"a"},
		"add_invidious_video":                      {"a"},
		"add_youtube_video_using_invidious_player": {"a"},
		"add_youtube_video_from_id":                {`youtube_id: "abcdefghijk"`, `youtube_id" = "-_345678901"`, `youtube_id="short"`, "youtube_id\n:\n\"ABCDEFGHIJK\""},
		"add_pdf_download_link":                    {"a"},
		"nl2br":                                    {"a\nb", "\n\n", "\r\n"},
		"convert_text_link":                        {"https://a.example/b?c=d&e#f.", "see http://a", `<a href="https://b.example/">b</a>`, "HTTPS://A.B/,", "xhttp://a", "https:\\//a", "https://é.example/é"},
		"convert_text_links":                       {"http://a.example.", "https://a!b"},
		"fix_medium_images":                        {`<figure class="paragraph-image"><img src=s><noscript><img src=b><p>c</noscript></figure>`, `<figure class="x paragraph-image"><figure class=paragraph-image><noscript>a</noscript></figure><noscript><td>b</noscript></figure>`, `<figure class=paragraph-image>a</figure>`, `<figure class=paragraph-image><i><figure class=paragraph-image><noscript>a</noscript></figure></i><noscript>b</noscript></figure>`, `<svg><figure class=paragraph-image><noscript>a<noscript>b</noscript></noscript></figure></svg>`, `<table><figure class=paragraph-image><noscript><tr><td>x</noscript></figure>`, `<p><figure class=paragraph-image><noscript></noscript></figure>`},
		"use_noscript_figure_images":               {`<figure><img src=a><noscript><img src=b></noscript></figure>`, `<figure><figure><img><noscript><b>x</noscript></figure><figcaption>c</figcaption></figure>`, `<figure><noscript><img></noscript></figure>`, `<svg><figure><img><noscript><b>c</b><noscript>d</noscript></noscript></figure></svg>`, `<figure><img><noscript></noscript><noscript></figure></noscript></figure>`},
		"add_enclosure_links":                      {"a"},
		"add_castopod_episode":                     {"a"},
		"add_hn_links_using_hack":                  {`<p><a href="https://news.ycombinator.com/item?id=1">a</a>`, `<a href="https://news.ycombinator.com/%zz">`, `<table><tr><td><a href="https://news.ycombinator.com/a b?c=é&amp;d#e">`, `<a href="https://news.ycombinator.com/https://news.ycombinator.com/">`, `<a href="http://news.ycombinator.com/">`},
		"add_hn_links_using_opener":                {`<p><a href="https://news.ycombinator.com/item?id=1">a</a>`, `<a href="https://news.ycombinator.com/a b?c=é&amp;d#e">`},
		"remove_tables":                            {"<table><caption>a<colgroup><col><thead><tr><th>b<tbody><tr><td>c<table><tr><td>d</table>e<tfoot><tr><td>f</table>g", "<svg><td>a<th>b</td></svg>", "<pre><table><tr><td>\na</table></pre>", "<table>a", "<td>"},
		"remove_clickbait":                         {"a"},
		"fix_ghost_cards":                          {card("a", "b", "c"), card("a", "b", "c") + card("d", "a b", "b"), card("a", "", "c"), card("", "b", ""), "<p>x</p>", " ", "a", `<figure class=kg-card>` + card("a", "b", "c") + `</figure>`, `<figure class="kg-card"><a class=kg-bookmark-container href=x><div class=kg-bookmark-title>` + card("a", "b", "c") + card("d", "e", "") + `</div></a></figure>`},
		"remove_img_blur_params":                   {`<img src="https://a.example/b?blur=5&c=d#e">`, `<img src="/b?blur=0&c=d">`, `<img src="b?blur=%2B7">`, `<img src="b?blur=x">`, `<img src="%zz?blur=1">`, `<img src="é é?a&blur=3">`, `<img src="?blur=9223372036854775808">`, `<img src=a?blur=1 src=b>`},
	}
	contentRuleNames = func() []string {
		var names []string
		for name := range contentRules {
			names = append(names, name)
		}
		slices.Sort(names)
		return names
	}()
	contentAddresses = []string{
		"https://www.youtube.com/watch?v=abc", "https://youtube.com/shorts/12345678901", "https://youtube.com/shorts/short", "https://m.youtube.com/watch?a=b&v=x%22y", "https://www.youtube.com:443/watch?v=", "https://notyoutube.com/watch?v=a", "https://tube.example/watch?v=a&t=3&b=c+d", "https://tube.example:8080/watch?b;v=1&v=2", "https://[::1]:80/watch?v=a",
		"https://site.example/a.pdf", "https://site.example/a.pdf?b", "https://site.example/\"é\u00ad.pdf", "%zz.pdf", "xkcd.com", "https://podcast.example/@a/b",
		"https://xkcd.com/1/", "https://www.medium.com/a", "https://www.quantamagazine.org/a", "https://vnexpress.net/a", "https://oglaf.com/a", "https://framatube.org/a", "https://www.qwantz.com/a", "https://heise.de/a", "https://phoronix.com/", "https://blog.cloudflare.com/a", "https://www.bleepingcomputer.com/", "https://theverge.com/", "https://ilpost.it/", "https://www.www.xkcd.com/", "https://XKCD.com/", "https://xkcd.com:443/",
	}
	siteContents = []string{
		`<img src="https://media.oglaf.com/story/ttabc.gif" title=t>`, `<img src='/assets/categories/a.png'>`, `<div class="ia_ad">a</div>`, `<div align=left>b</div>`, `<h6>a</h6><h6 class=byline>b</h6><div id=comments>c</div>`, `<table border="0"><tr><td>a</table>`, `<table border=1><tr><td>b</table>`, `<p class=Normal><strong><a>x</a></strong></p>`, `<p class=Normal><strong>y</strong><a>z</a></p>`, `<p>q<span class=leggi-anche></span></p>`,
		`<figure class=kg-image-card><figure class=kg-image></figure><img src=a></figure>`, `<ul class="link_content ul-temp"><li>a</ul>`, `<div class="duet--recirculation--related-list">a</div>`, `<p class=hidden>b</p>`, `<img src=a title=b>`, `<a href="mailto:a?subject=b">c</a>`, `<figure class=paragraph-image><noscript><img src=b></noscript></figure>`,
	}
)

// card is what Ghost makes of a link.
func card(address, title, author string) string {
	return `<figure class="kg-card kg-bookmark-card"><a class="kg-bookmark-container" href="` + address + `"><div class="kg-bookmark-title">` + title + `</div><span class="kg-bookmark-author">` + author + `</span></a></figure>`
}

// maxGrowth is how many times longer the patterns of a case can make a content, which is short itself. Each program could
// otherwise need any amount of memory.
const maxGrowth = 1000

// contentCase has rules for content, and entries that they can find something in.
func (r ruleRandom) contentCase() ruleCase {
	result := ruleCase{ReadingSpeed: 200, CJKReadingSpeed: 500, FeedURL: "https://feeds.example/rss", SiteURL: "https://site.example/"}
	var pieces []string
	if r.IntN(6) > 0 {
		var rules []string
		growth := 1
		for range 1 + r.IntN(3) {
			rule, found, times := r.contentRule()
			if growth *= times; growth > maxGrowth {
				break
			}
			rules, pieces = append(rules, rule), append(pieces, found...)
		}
		result.Rewrite = strings.Join(rules, r.pick(",", ", ", "\n", " "))
		if r.IntN(8) == 0 {
			result.Rewrite = r.damagedRules(result.Rewrite)
		}
	} else {
		pieces = siteContents
	}
	for range 1 + r.IntN(3) {
		entry := ruleEntry{URL: r.pick(contentAddresses...), Title: r.sentence(6), Tags: []string{}, Enclosures: []string{}, Seconds: 1, ReadingTime: 1}
		for range r.IntN(3) {
			entry.Enclosures = append(entry.Enclosures, r.pick("", "https://a.example/b.mp3", "a?b&c=\"d'<", "é"))
		}
		var content strings.Builder
		for range r.IntN(5) {
			switch r.IntN(4) {
			case 0:
				content.WriteString(r.markup(r.IntN(6)))
			case 1:
				content.WriteString("<" + r.element() + ">" + r.pick(pieces...))
			default:
				content.WriteString(r.pick(pieces...) + r.pick("", " ", "\n", "a"))
			}
		}
		entry.Content = content.String()
		result.Entries = append(result.Entries, entry)
	}
	return result
}

// contentRule returns a rule, pieces of content for it, and how many times longer a pattern can make the content.
func (r ruleRandom) contentRule() (string, []string, int) {
	switch r.IntN(8) {
	case 0, 1:
		return "remove(" + strconv.Quote(r.selector(2)) + ")", []string{r.markup(8), r.markup(20)}, 1
	case 2:
		name := r.pick("replace", "replace", "replace_title")
		replacement := r.pick("$1", "<$0>", "${1}x", "", "b\r\n", "<p>$0")
		return name + "(" + r.quoted(r.pick(r.pattern(2), "a", "<(/?)b", "(?i)(a)|t", "^", "x*", "(", `\s+`)) + r.pick("|", ",", " ", "") + r.quoted(replacement) + ")", []string{r.markup(6)}, 2 + len(replacement)
	case 3:
		encoded := base64.StdEncoding.EncodeToString([]byte(r.pick("plain", "<b>x</b>", "a\r\nb", "\xffé", "", "cGxhaW4=")))
		rule := "base64_decode" + r.pick("", "", `("p")`, `("*")`, `("p, body")`, `("[")`, `(":contains(a)")`, `()`)
		return rule, []string{encoded, "<p>" + encoded + "</p>", "<p> " + encoded[:len(encoded)/2] + "\n" + encoded[len(encoded)/2:] + " ", "<p><b>" + encoded + "</b>x", "<style>" + encoded + "</style>", "QQ", "QR==", "Q Q==", "<svg><style>" + encoded + "</style>", "<title>" + encoded + "</title>"}, 1
	case 4:
		return r.pick("none", "remove", `replace("a")`, "remove()", "1 2", `"x"`, "_", "é", "// x", "/* */ nl2br", `'a' nl2br`, "`a`", "remove(\"p\" \"b\")", `NL2BR`), []string{"<p>a\nb</p>"}, 1
	default:
		name := contentRuleNames[r.IntN(len(contentRuleNames))]
		return name, contentRules[name], 1
	}
}

// quoted returns a text in the quotation marks of Go, which can have broken bytes inside.
func (r ruleRandom) quoted(text string) string {
	if r.IntN(3) == 0 {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(text) + `"`
	}
	return strconv.Quote(text)
}

// damagedRules changes single bytes, mostly to ones that have a meaning for the scanner of Go.
func (r ruleRandom) damagedRules(rules string) string {
	for range 1 + r.IntN(2) {
		at := r.IntN(len(rules) + 1)
		piece := r.pick(`"`, `\`, `'`, "`", "/*", "*/", "//", "(", ")", "|", ",", "\n", " ", "0x", "1_", ".5e", "é", `\x`, `\400`, `\u12`, `\'`)
		end := min(len(rules), at+r.IntN(2))
		rules = rules[:at] + piece + rules[end:]
	}
	return rules
}

// largeContent is a case whose time shows how the work grows.
type largeContent struct {
	name string
	ruleCase
}

// largeContents returns contents that are quick to change, as long as no step looks at all of the content for each of its
// parts, and as long as the stack does not grow with the rule.
func largeContents() []largeContent {
	with := func(name, address, rules, content string) largeContent {
		entry := ruleEntry{Title: "a", URL: address, Content: content, Tags: []string{}, Enclosures: []string{}, Seconds: 1, ReadingTime: 1}
		return largeContent{name, ruleCase{
			Rewrite: rules, ReadingSpeed: 200, CJKReadingSpeed: 500, FeedURL: "https://a.example/", SiteURL: "https://a.example/", Entries: []ruleEntry{entry},
		}}
	}
	nested := func(start string, levels int, end string) string {
		return `remove("` + strings.Repeat(start, levels) + end + strings.Repeat(")", levels) + `")`
	}
	small := "<p>x</p><i><b>y</b></i>"
	return []largeContent{
		with("comments and a rule for the site", "https://blog.cloudflare.com/a", "",
			"<figure class=kg-image-card><figure class=kg-image></figure></figure>"+strings.Repeat("<!---->", 200_000)),
		with("deep elements", "https://a.example/b", `remove("div > div div:has(b + i) > i, div:not(:has(i)) ~ b")`,
			strings.Repeat(strings.Repeat("<div>", 400)+"<b>x</b><!-- --><i>y</i>"+strings.Repeat("</div>", 400), 200)),
		with("unclosed formatting elements", "https://a.example/b", "add_mailto_subject",
			`<p><a href="mailto:a@a.example?subject=b"><b><i><u><s><tt><big><em class=a>`+strings.Repeat("</p><p>x", 20_000)),
		with("selectors inside of :has", "https://a.example/b", nested("i:has(", 1000, "b"), small),
		with("selectors inside of :not", "https://a.example/b", nested("i:not(", 1000, "b"), small),
		with("selectors inside of both", "https://a.example/b", nested("i:not(:has(", 500, "b"+strings.Repeat(")", 500)), small),
	}
}
