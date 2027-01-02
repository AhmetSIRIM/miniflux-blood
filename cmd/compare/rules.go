package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/AhmetSIRIM/miniflux-blood/cmd/internal/programs"
)

// patternCase is a pattern of a rule, what comes in its place, and texts to look at.
type patternCase struct {
	Pattern     string   `json:"pattern"`
	Replacement string   `json:"replacement"`
	Texts       []string `json:"texts"`
}

// patternResult has the texts after the replacement, and nil for those without the pattern.
type patternResult struct {
	IsValid bool      `json:"is_valid"`
	Texts   []*string `json:"texts"`
}

// ruleCase has entries of a feed, and the settings of its user under the names that they have in Miniflux.
type ruleCase struct {
	UserBlock       string      `json:"user_block_filter_entry_rules"`
	UserKeep        string      `json:"user_keep_filter_entry_rules"`
	FeedBlock       string      `json:"block_filter_entry_rules"`
	FeedKeep        string      `json:"keep_filter_entry_rules"`
	Blocklist       string      `json:"blocklist_rules"`
	Keeplist        string      `json:"keeplist_rules"`
	URLRewrite      string      `json:"url_rewrite_rules"`
	Rewrite         string      `json:"rewrite_rules"`
	ShowReadingTime bool        `json:"show_reading_time"`
	ReadingSpeed    int         `json:"default_reading_speed"`
	CJKReadingSpeed int         `json:"cjk_reading_speed"`
	NewTab          bool        `json:"open_external_links_in_new_tab"`
	FeedURL         string      `json:"feed_url"`
	SiteURL         string      `json:"site_url"`
	Entries         []ruleEntry `json:"entries"`
}

type ruleEntry struct {
	Title       string   `json:"title"`
	URL         string   `json:"url"`
	CommentsURL string   `json:"comments_url"`
	Content     string   `json:"content"`
	Author      string   `json:"author"`
	Tags        []string `json:"tags"`
	Enclosures  []string `json:"enclosures"`
	Seconds     int64    `json:"seconds"`
	Nanos       int64    `json:"nanos"`
	ReadingTime int      `json:"reading_time"`
}

type ruleResult struct {
	IsValidURLRewrite bool        `json:"is_valid_url_rewrite"`
	Entries           []ruleEntry `json:"entries"`
}

// compareRules gives patterns, and entries with rules, to the program of src/comparison. The package regexp, which
// Miniflux uses, says what the patterns find, and Miniflux itself what the rules do.
func compareRules(ours, theirs string, seed uint64) error {
	caseSeed = seed
	random := ruleRandom{rand.New(rand.NewPCG(seed, 1))}
	patterns := slices.Concat(fixedPatterns, groupPatterns(), casePatterns(), largePatterns())
	for range 100_000 {
		patterns = append(patterns, random.patternCase())
	}
	pairs, refused, differences := 0, 0, 0
	answers, err := answersOf[patternResult](ours, "patterns", patterns, timeForMany)
	if err != nil {
		return err
	}
	for i, given := range patterns {
		expected := apply(given)
		pairs += len(expected.Texts)
		if !expected.IsValid {
			refused++
		}
		if line := differenceIn(expected, answers[i]); line != "" {
			differences++
			if differences <= 20 {
				fmt.Printf("%.200q with %q: %s\n", given.Pattern, given.Replacement, line)
			}
		}
	}
	fmt.Printf("%d patterns with %d texts, %d refused by Go, %d differ\n", len(patterns), pairs, refused, differences)

	differentTrees, err := compareTrees(ours, theirs, ruleRandom{rand.New(rand.NewPCG(seed, 2))})
	if err != nil {
		return err
	}

	cases := make([]ruleCase, 0, 20_000)
	for range cap(cases) {
		cases = append(cases, random.ruleCase(time.Now().Unix()))
	}
	differentCases, err := compareCases(ours, theirs, "entries", "sets of rules", cases, timeForMany)
	if err != nil {
		return err
	}
	cases = cases[:0]
	for range 60_000 {
		cases = append(cases, random.contentCase())
	}
	differentContents, err := compareCases(ours, theirs, "contents", "sets of rules for content", cases, timeForMany)
	if err != nil {
		return err
	}
	// Cleaning hides what it takes away, so a few cases are enough to see that it comes last.
	differentCleaned, err := compareCases(ours, theirs, "entries", "of these sets with cleaning", cases[:5_000], timeForMany)
	if err != nil {
		return err
	}
	differentLarge := 0
	var failures error
	for _, large := range largeContents() {
		// Both programs need a small part of this time, unless it grows with the square of the content.
		different, err := compareCases(ours, theirs, "contents", "large content with "+large.name, []ruleCase{large.ruleCase}, 15*time.Second)
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("large content with %s: %w", large.name, err))
		}
		differentLarge += different
	}
	if failures != nil {
		return failures
	}
	if differences+differentTrees+differentCases+differentContents+differentCleaned+differentLarge > 0 {
		return errors.New("the programs do not agree")
	}
	return nil
}

// compareCases gives sets of rules with entries to both programs, and returns how many have different results.
func compareCases(ours, theirs, kind, name string, cases []ruleCase, limit time.Duration) (int, error) {
	expected, err := answersOf[ruleResult](theirs, kind, cases, limit)
	if err != nil {
		return 0, err
	}
	actual, err := answersOf[ruleResult](ours, kind, cases, limit)
	if err != nil {
		return 0, err
	}
	given, kept, changed, different := 0, 0, 0, 0
	for i := range cases {
		given += len(cases[i].Entries)
		kept += len(expected[i].Entries)
		contents := map[string]bool{}
		for _, entry := range cases[i].Entries {
			contents[entry.Title+"\n"+onlyUTF8(entry.Content)] = true
		}
		for _, entry := range expected[i].Entries {
			if !contents[entry.Title+"\n"+entry.Content] {
				changed++
			}
		}
		if !reflect.DeepEqual(expected[i], actual[i]) {
			different++
			if different <= 20 {
				text, _ := json.Marshal(cases[i])
				goes, _ := json.Marshal(expected[i])
				comes, _ := json.Marshal(actual[i])
				// The start of a large result can be the same.
				same := 0
				for same < min(len(goes), len(comes)) && goes[same] == comes[same] {
					same++
				}
				from := max(0, same-10_000)
				fmt.Printf("%.20000s\n  from byte %d, the first different one is %d\n  Miniflux %.20000s\n  ours     %.20000s\n", text, from, same, goes[from:], comes[from:])
			}
		}
	}
	fmt.Printf("%d %s for %d entries, %d kept by Miniflux and %d changed, %d differ\n", len(cases), name, given, kept, changed, different)
	return different, nil
}

// timeForMany is how much time a program has for cases that are small, but many.
const timeForMany = 5 * time.Minute

// caseSeed has made the cases.
var caseSeed uint64

// answersOf gives each case to a program as a line, and reads a line for each result.
func answersOf[Result, Case any](program, kind string, cases []Case, limit time.Duration) ([]Result, error) {
	var input bytes.Buffer
	var output, messages lineCounter
	encoder := json.NewEncoder(&input)
	for _, item := range cases {
		if err := encoder.Encode(item); err != nil {
			return nil, err
		}
	}
	command := exec.Command(program, kind)
	command.Env = append(os.Environ(), "YOUTUBE_EMBED_URL_OVERRIDE=https://videos.example/$1?a=", "INVIDIOUS_INSTANCE=invidious.example")
	command.Stdin, command.Stdout, command.Stderr = &input, &output, &messages
	place := func() string { return fmt.Sprintf("seed %d, case %d of the %s", caseSeed, output.count()+1, kind) }
	if err := programs.Run(command, limit, place); err != nil {
		text := messages.text.String()
		if output.isFull || messages.isFull {
			err = fmt.Errorf("%s: it writes more than %d MiB: %w", place(), maxOutput>>20, err)
		}
		return nil, fmt.Errorf("%s %s: %w: %s", program, kind, err, text[max(0, len(text)-2000):])
	}
	decoder := json.NewDecoder(&output.text)
	results := make([]Result, len(cases))
	for i := range results {
		if err := decoder.Decode(&results[i]); err != nil {
			return nil, fmt.Errorf("%s %s: result %d: %w", program, kind, i, err)
		}
	}
	return results, nil
}

func apply(given patternCase) patternResult {
	pattern, err := regexp.Compile(given.Pattern)
	if err != nil {
		return patternResult{}
	}
	result := patternResult{IsValid: true}
	for _, text := range given.Texts {
		var replaced *string
		whole := onlyUTF8(text)
		if pattern.MatchString(whole) {
			replaced = new(pattern.ReplaceAllString(whole, given.Replacement))
		}
		if !slices.EqualFunc(charactersIn(pattern, text), charactersIn(pattern, whole), slices.Equal) {
			replaced = new("another result for the broken bytes")
		}
		result.Texts = append(result.Texts, replaced)
	}
	return result
}

// onlyUTF8 puts a replacement character in the place of each broken byte, as our program does with every feed.
func onlyUTF8(text string) string { return string([]rune(text)) }

// charactersIn returns where the matches and their groups are, counted in characters, where a broken byte is one.
func charactersIn(pattern *regexp.Regexp, text string) [][]int {
	places := pattern.FindAllStringSubmatchIndex(text, -1)
	before := make([]int, len(text)+1)
	count := 0
	for at := range text {
		before[at] = count
		count++
	}
	before[len(text)] = count
	for _, place := range places {
		for i, at := range place {
			if at >= 0 {
				place[i] = before[at]
			}
		}
	}
	return places
}

func differenceIn(expected, actual patternResult) string {
	if expected.IsValid != actual.IsValid {
		return fmt.Sprintf("valid in Go is %t", expected.IsValid)
	}
	for i := range expected.Texts {
		if i >= len(actual.Texts) {
			return "results are missing"
		}
		if goes, comes := textOf(expected.Texts[i]), textOf(actual.Texts[i]); goes != comes {
			return fmt.Sprintf("text %d: Go %.200s, ours %.200s", i, goes, comes)
		}
	}
	return ""
}

func textOf(text *string) string {
	if text == nil {
		return "nothing"
	}
	return strconv.Quote(*text)
}

// fixedPatterns are the syntax and the replacements that matter most, one by one.
var fixedPatterns = func() []patternCase {
	texts := []string{"", "a", "ab", "abcabc", "foo bar", "FOO\nbar\n", "a.b*c", "日本語 ok", "K\u212ak ſsS", "x\xffy\xe6\x97", "aXbXc", "{1}"}
	var cases []patternCase
	for _, pattern := range []string{
		"", "a", "a*", "a*?", "(a)(b)?", "(?P<name>a)|(?<other>b)", "(?<a>a)|(?<b>b)", "^", "$", "(?m)^", "(?m)$", "(?m)^.*$", `\b`, `\B`, `\A`, `\z`, `\Z`, ".", "(?s).", "(?U)a+", "(?U)a+?",
		"(?i)foo", "(?i)k", "(?i)s", "(?i)[^k]", "(?i)[^s-t]", "(?i:f)oo", "(?i)F(?-i)OO", "a|b|", "|a", "(|a)*", "(|a)+", "(a*)*", "(a*)+", "(a|b)*?c", "(?:)*", "a{2}", "a{0}", "a{,2}", "{1}", "{", "x{2}{3}", "a**",
		`\Qa.b*\E`, `\Qa.b`, `\Q\E*`, `\x{FFFD}`, `[\x{FFFD}]`, `\x{D800}`, `[\x{D7FF}-\x{E000}]`, `\xff`, `\377`, `\101`, `\pL+`, `\p{^L}`, `\P{^L}`, `\p{Han}`, `\p{script=Han}`, `[[:word:]]+`, `[[:^word:]]+`, `[^[:^word:]]+`, `[a&&b]`, `[a~~b]`, `[a--b]`, "[]a]", "[^]a]", "[a-]", "[-a]",
		`\d+|\D+`, `\w+`, `\W+`, `\s+`, `\S+`, `(?i)\w+`, `(?i)\W+`, `[\d-z]`, `[z-\d]`, "(?i)(?i)a", "a(?i)b|c", "(a(?i)b)c", `a*(?i)*`, `a*(?i)*(?i)+?`, "(?=a)", "(?<!a)", `\C`, `(a)\1`, `\u0061`, "a++", "(?>a)", "é", "(?i)É", "(?i)ß", "(?i)ẞ", "(?i)İ", "(?i)ı",
	} {
		cases = append(cases, patternCase{pattern, "<$0|$1|$2>", texts})
	}
	for _, replacement := range []string{
		"", "$", "$$", "$$1", "$1", "${1}", "$1x", "${1}x", "$01", "$00", "$0", "$9", "$name", "${name}", "$name1", "${name", "${}", "$-", "$ 1", "${1 }", "$1$2", "$2$1", "$é", "$nameé", "$٣", "x$", "$1000000000", "$123456789", "$1_", "$1-", "$A", "${a b}", "$$$1", "$same", "${same}${1}",
	} {
		cases = append(cases, patternCase{"(a)(?P<name>b)?", replacement, texts}, patternCase{"(?P<name1>a)|b(c)", replacement, texts}, patternCase{"b*", replacement, texts}, patternCase{"(?i)(?:x)(.)", replacement, texts})
	}
	return cases
}()

// groupPatterns look for every group that has a name among all characters at the border of one.
func groupPatterns() []patternCase {
	names := []string{"Any", "Assigned", "ASCII", "Nonsense", "lu", "L u", "greek", "GREEK", "Old_Italic", "old italic", "L&", ""}
	chars := map[rune]bool{}
	for _, tables := range []map[string]*unicode.RangeTable{unicode.Categories, unicode.Scripts} {
		for name, table := range tables {
			names = append(names, name)
			for _, part := range table.R16 {
				for _, char := range []rune{rune(part.Lo) - 1, rune(part.Lo), rune(part.Hi), rune(part.Hi) + 1} {
					chars[char] = true
				}
			}
			for _, part := range table.R32 {
				for _, char := range []rune{rune(part.Lo) - 1, rune(part.Lo), rune(part.Hi), rune(part.Hi) + 1} {
					chars[char] = true
				}
			}
		}
	}
	names = slices.AppendSeq(names, maps.Keys(unicode.CategoryAliases))
	slices.Sort(names)
	var text strings.Builder
	for _, char := range slices.Sorted(maps.Keys(chars)) {
		if utf8.ValidRune(char) {
			text.WriteRune(char)
		}
	}
	var cases []patternCase
	for _, name := range names {
		for _, form := range []string{`\p{%s}`, `(?i)\P{%s}`, `(?i)[^\p{%s}x]`} {
			cases = append(cases, patternCase{fmt.Sprintf(form, name), "", []string{text.String()}})
		}
	}
	return cases
}

// casePatterns look for every character that has other cases, without regard to the case.
func casePatterns() []patternCase {
	var cases []patternCase
	for char := rune(0); char <= unicode.MaxRune; char++ {
		if unicode.SimpleFold(char) == char {
			continue
		}
		text := string([]rune{max(char-1, 0), char, char + 1})
		for other := unicode.SimpleFold(char); other != char; other = unicode.SimpleFold(other) {
			text += string(other)
		}
		cases = append(cases, patternCase{"(?i)" + string(char), "_", []string{text}}, patternCase{fmt.Sprintf(`(?i)[^\x{%x}-\x{%x}]`, char, char+1), "_", []string{text}})
	}
	return cases
}

// largePatterns take long where a program tries one way after the other.
func largePatterns() []patternCase {
	text := strings.Repeat("a", 5000)
	mixed := strings.Repeat("The quick brown fox, ğüş 日本. ", 200)
	return []patternCase{
		{"(a*)*b", "", []string{text}},
		{"(a|a)*b", "", []string{text}},
		{"(a|aa)+$", "x", []string{text}},
		{"(?:a?){100}a{100}", "x", []string{text}},
		{"(.*)(.*)(.*)(.*)(.*)x", "$3", []string{text, mixed}},
		{"(a{0,30}){30}[bc]", "", []string{text}},
		{`[\s\S]{0,1000}!`, "", []string{text, mixed}},
		{`\pL{500}[0-9]`, "", []string{text, mixed}},
		{"(?i)(" + strings.Repeat("fox|dog|cat|", 500) + "bird)", "<$1>", []string{text, mixed}},
		{strings.Repeat("(a)", 200) + "[bc]", "$200", []string{text}},
		{strings.Repeat("(", 30) + "a" + strings.Repeat(")*", 30), "x", []string{text}},
	}
}

type ruleRandom struct{ *rand.Rand }

func (r ruleRandom) pick(options ...string) string { return options[r.IntN(len(options))] }

var (
	characterPatterns = []string{
		"a", "b", "c", "A", "B", "ab", "x", "k", "K", "s", "ß", "ſ", "σ", "ς", "é", "É", "ğ", "İ", "ı", "i", "日", "-", "_", "1", " ", ",", ".", ".", ".", "(?s:.)", "{", "}", "]",
		`\d`, `\D`, `\w`, `\W`, `\s`, `\S`, `\pL`, `\PL`, `\p{Lu}`, `\p{^Lu}`, `\p{Greek}`, `\P{Han}`, `\pN`, `\p{Any}`, `\p{Cn}`, `\p{LC}`, `\p{Lowercase_Letter}`, `\n`, `\x41`, `\x{1F600}`, `\Qa.b\E`, `\.`, `\07`,
		`[a-c]`, `[^a-c]`, `[^a]`, `[[:alpha:]]`, `[[:^alnum:]x]`, `[[:word:]]`, `[\d-]`, `[\pL\s]`, `[^\W_]`, `[é-ÿ]`, `[k-t]`, `[K]`, `[\x00-\x{10FFFF}]`, `[^\x00-\x{10FFFF}]`, `[^\n]`,
	}
	placePatterns = []string{"^", "$", `\b`, `\B`, `\A`, `\z`, "(?m:^)", "(?m:$)", "(?m)^", "(?m)$"}
	repetitions   = []string{"*", "+", "?", "*?", "+?", "??", "{2}", "{0,2}", "{1,}", "{2,3}?", "{0}", "{0,}", "{3}", "*", "+"}
	textPieces    = []string{
		"a", "b", "c", "A", "B", "ab", "abc", "x", "X", "k", "K", "\u212a", "s", "S", "ſ", "ß", "σ", "Σ", "ς", "é", "É", "e\u0301", "ğ", "Ğ", "İ", "ı", "i", "I", "日", "本", "-", "_", "1", "٣", " ", "\n", "\r", "\t", ".", "a.b",
		"{", "}", "]", "😀", "\ufffd", "\x00", "ǅ", "\xff", "\xc3", "\xe6\x97", "\x80", "\xed\xa0\x80", "\u0378", "aaa", "\u2028",
	}
	words = []string{
		"the", "cat", "cats", "dog", "foo", "foobar", "bar", "http://", "example.com", "/article/", "?id=", "123", "2024", "news", "News", "breaking", " ", "-", "ğüş", "日本語", "é", "\n", "aaaa", "abab", "k", "K", "s",
	}
)

func (r ruleRandom) patternCase() patternCase {
	isLong := r.IntN(4) == 0
	pattern, pieces := "", 9
	if isLong {
		pattern, pieces = r.longPattern(3), []int{20, 200, 600}[r.IntN(3)]
	} else {
		pattern = r.pattern(4)
	}
	if r.IntN(8) == 0 {
		pattern = r.damaged(pattern)
	}
	if r.IntN(10) == 0 {
		pattern = r.pick("(?i)", "(?s)", "(?m)", "(?U)", "(?im)", "(?-s)") + pattern
	}
	result := patternCase{Pattern: pattern, Replacement: r.pick("<$0|$1|$2|${3}>", "<$0|$1|$2|${3}>", "$2$1", "-", "")}
	for range 5 {
		var text strings.Builder
		for range r.IntN(pieces) {
			if isLong && r.IntN(6) > 0 {
				text.WriteString(r.pick(words...))
			} else {
				text.WriteString(r.pick(textPieces...))
			}
		}
		result.Texts = append(result.Texts, text.String())
	}
	return result
}

func (r ruleRandom) pattern(depth int) string {
	switch kind := r.IntN(20); {
	case depth <= 0 || kind < 6:
		return r.pick(characterPatterns...)
	case kind < 8:
		return r.pick(placePatterns...)
	case kind < 12:
		row := ""
		for range r.IntN(4) {
			row += r.pattern(depth - 1)
		}
		return row
	case kind < 14:
		alternatives := r.pattern(depth - 1)
		for range 1 + r.IntN(3) {
			alternatives += "|"
			if r.IntN(5) > 0 {
				alternatives += r.pattern(depth - 1)
			}
		}
		return r.pick("(", "(?:", "(?i:", "(?i-s:", "(?P<n"+strconv.Itoa(r.IntN(1_000_000))+">", "(?U:") + alternatives + ")"
	default:
		part := r.pattern(depth - 1)
		if r.IntN(3) == 0 || utf8.RuneCountInString(part) > 1 && part[0] != '(' && part[0] != '[' {
			part = r.pick("(", "(?:", "(?i:") + part + ")"
		}
		part += r.pick(repetitions...)
		for r.IntN(6) == 0 {
			// Go refuses two operators in a row, but takes them with flags between them.
			part += r.pick("(?i)", "(?-i)", "(?U)", "(?s)(?m)") + r.pick(repetitions...)
		}
		return part
	}
}

// longPattern makes patterns that have more text in them, like those of users.
func (r ruleRandom) longPattern(depth int) string {
	switch kind := r.IntN(12); {
	case kind == 0:
		var alternatives []string
		for range 2 + r.IntN(70) {
			alternatives = append(alternatives, r.pick(words...)+r.pick(words...))
		}
		return "(" + strings.Join(alternatives, "|") + ")"
	case kind == 1:
		return r.pick(words...) + ".*" + r.pick(words...)
	case kind == 2:
		return r.pick(placePatterns...) + r.pick(words...) + r.pick(placePatterns...)
	case kind == 3:
		return r.pick("[a-z]", `\w`, ".", "[^a]", `\pL`, "a", "(?:ab)", "[^/]") + "{" + strconv.Itoa(1+r.IntN(40)) + r.pick("", ",", ",50") + "}" + r.pick("", "?")
	case kind == 4:
		return "(?i:" + r.pick(words...) + r.pick(words...) + ")"
	case kind == 5:
		return r.pick("(", "(?:") + r.longPattern(depth-1) + ")" + r.pick("*", "+", "?", "*?", "+?")
	case kind == 10:
		return r.pattern(2)
	case kind == 11:
		return "(" + r.pick(words...) + ")?" + r.pick(words...)
	case depth <= 0:
		return r.pick(words...)
	case kind == 9:
		return r.longPattern(depth-1) + "|" + r.longPattern(depth-1)
	default:
		return r.longPattern(depth-1) + r.longPattern(depth-1)
	}
}

// damaged changes single characters, mostly to ones that have a meaning.
func (r ruleRandom) damaged(pattern string) string {
	chars := []rune(pattern)
	special := []rune(`()[]{}*+?|\^$-,:P<>iA0z.Qp`)
	for range 1 + r.IntN(2) {
		if len(chars) == 0 {
			break
		}
		at := r.IntN(len(chars))
		switch r.IntN(3) {
		case 0:
			chars = slices.Delete(chars, at, at+1)
		case 1:
			chars = slices.Insert(chars, at, special[r.IntN(len(special))])
		case 2:
			chars[at] = special[r.IntN(len(special))]
		}
	}
	return string(chars)
}

func (r ruleRandom) ruleCase(now int64) ruleCase {
	result := ruleCase{
		UserBlock: r.rules(now), UserKeep: r.rules(now), FeedBlock: r.rules(now), FeedKeep: r.rules(now),
		URLRewrite: r.pick("", "", "  ", `rewrite("^https?://([^/]+)/(.*)$"|"https://$1/full/$2")`, `rewrite("a"|"b$0")`, `rewrite("(?i)(A)|t"|"${1}x")`, `rewrite("a"|"")`, `rewrite("["|"x")`, `rewrite("a"|"b") `, `rewrite("a|b"|"c"|"d")`,
			"rewrite(\"a\nb|t\"|\"\n\")", `rewrite('a'|'b')`, `rewrite("$"|"?ref=feeds.example")`, `rewrite("x*"|"-")`, `rewrite("^.*$"|"page")`),
		ShowReadingTime: r.IntN(4) > 0, ReadingSpeed: 1 + r.IntN(300), CJKReadingSpeed: 1 + r.IntN(600), NewTab: r.IntN(2) == 0,
		FeedURL: r.pick("https://feeds.example/rss", "https://site.example/feed", ":"), SiteURL: "https://site.example/",
	}
	if r.IntN(4) == 0 {
		result.Blocklist = r.rulePattern()
	}
	if r.IntN(4) == 0 {
		result.Keeplist = r.rulePattern()
	}
	for range 1 + r.IntN(4) {
		entry := ruleEntry{
			Title: r.sentence(6), CommentsURL: r.pick("", "https://site.example/comments"), Content: r.content(), Author: r.pick("", "Ada", "Ada Lovelace", "ada@site.example"), Tags: []string{}, Enclosures: []string{},
			URL: "https://site.example/" + r.pick("", "a", "b/t", "news?id=1", "a?utm_source=rss&b=2", "a?ref=feeds.example", "%zz", "é"),
			// Far enough from every age in a rule, so that the time the programs take does not matter.
			Seconds: now - int64(r.IntN(200)-20)*3600 - 1800,
		}
		if r.IntN(3) == 0 {
			entry.Seconds, entry.Nanos = ruleDays[r.IntN(len(ruleDays))].Unix()+int64(r.IntN(3)-1), int64(r.IntN(2))
		}
		if r.IntN(5) == 0 {
			entry.ReadingTime = r.IntN(3)
		}
		for range r.IntN(3) {
			entry.Tags = append(entry.Tags, r.pick("news", "News", "c++", "", "日本", "a=b"))
		}
		result.Entries = append(result.Entries, entry)
	}
	return result
}

var ruleDays = []time.Time{
	time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC), time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(1969, 12, 31, 0, 0, 0, 0, time.UTC), time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC),
}

func (r ruleRandom) rules(now int64) string {
	var lines []string
	if r.IntN(2) == 0 {
		return ""
	}
	for range r.IntN(4) {
		switch r.IntN(8) {
		case 0:
			lines = append(lines, r.pick("", " ", "EntryTitle", "=news", "EntryTitle=", "Unknown=a", "entrytitle=a", "EntryDate=", "EntryDate=soon", "EntryDate=before:", "EntryDate=between:2024-01-01", "EntryDate=between:2024-01-01,2025-01-01,2026-01-01", "EntryDate=after:2023-02-29", "# a"))
		case 1, 2:
			day := func() string {
				if r.IntN(2) == 0 {
					return ruleDays[r.IntN(len(ruleDays))].Format(time.DateOnly)
				}
				return time.Unix(now-int64(r.IntN(10)-2)*86400, 0).UTC().Format(time.DateOnly)
			}
			lines = append(lines, "EntryDate="+r.pick("future", "before:"+day(), "after:"+day(), "between:"+day()+","+day(), "max-age:"+strconv.Itoa(r.IntN(10)-1)+"d", "max-age:"+strconv.Itoa(r.IntN(200))+"h",
				"max-age:d", "max-age:106751d", "max-age:106752d", "max-age:213504d", "max-age:9223372036854775807d", "max-age:+3d", "max-age:1.25h", "max-age:0.57m", "max-age:-3h", "max-age:30", "max-age:2562047h"))
		default:
			lines = append(lines, r.pick("", " ")+r.pick("EntryTitle", "EntryURL", "EntryCommentsURL", "EntryContent", "EntryAuthor", "EntryTag")+r.pick("=", " = ")+r.rulePattern()+r.pick("", "\r", " "))
		}
	}
	return strings.Join(lines, "\n")
}

func (r ruleRandom) rulePattern() string {
	if r.IntN(3) == 0 {
		return strings.ReplaceAll(r.pattern(2), "\n", "")
	}
	return r.pick("news", "(?i)news", "^$", "^.+$", "[", "(", "a=b", `\bcat\b`, "site|other", `c\+\+`, "日", "(?i)ADA", "^https://", "comments$", "<b>", "none of them", " ")
}

func (r ruleRandom) sentence(most int) string {
	var text strings.Builder
	for range r.IntN(most) {
		text.WriteString(r.pick(words...))
		text.WriteString(r.pick(" ", " ", "", "\u00a0", "\u3000"))
	}
	return text.String()
}

func (r ruleRandom) content() string {
	language := r.pick("word ", "日本語の文。", "한국어 문장 ", "ツ", "ꀀ", "ㄅ", "ǅ ", "1 ", "é, ")
	return r.pick("", "<p>", "<b>", "<a href=b>") + strings.Repeat(language, r.IntN(150)) + r.pick("", "<br>", "<script>a b c</script>", "&nbsp;", "&#x3042;") + r.sentence(80) + strings.Repeat(r.pick("字", "x ", "ab"), r.IntN(120))
}
