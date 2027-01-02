// Command tables writes the Blood files with the character tables. Run it in the root folder of the repository.
//
// The encodings are those of the WHATWG Encoding Standard, as golang.org/x/net and golang.org/x/text have them. The
// characters in names are those of appendix B of XML 1.0, fourth edition, and the entities those of HTML 4, as
// encoding/xml has them. Which characters can be printed, and which are letters or numbers, is what the packages strconv
// and unicode say, and the names of the character groups of Unicode those that regexp finds. Miniflux uses the same
// packages.
package main

import (
	"encoding/xml"
	"fmt"
	"go/ast"
	"go/build"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/htmlindex"
)

const lineWidth = 118

func main() {
	log.SetFlags(0)
	for path, text := range map[string]string{
		"src/charset/tables.blood":      charsetTables(),
		"src/charset/wide_tables.blood": wideTables(),
		"src/charset/sums_tests.blood":  wideSums(),
		"src/pattern/tables.blood":      patternTables(),
		"src/text/tables.blood":         textTables(),
		"src/xml/tables.blood":          xmlTables(),
	} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			log.Fatal(err)
		}
	}
}

func charsetTables() string {
	labels := map[string][]string{}
	for _, label := range mapKeys(packageDir("golang.org/x/text/encoding/htmlindex"), "nameMap") {
		encoding, err := htmlindex.Get(label)
		if err != nil {
			continue
		}
		name, err := htmlindex.Name(encoding)
		if err != nil {
			log.Fatal(err)
		}
		labels[name] = append(labels[name], strconv.Quote(label))
	}

	var single, wide, tables strings.Builder
	for _, name := range slices.Sorted(maps.Keys(labels)) {
		if wideName, ok := wideNames[name]; ok {
			wide.WriteString(arm(labels[name], "."+wideName))
			continue
		}
		constant := strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
		single.WriteString(arm(labels[name], constant))

		encoding, _ := charset.Lookup(name)
		if encoding == nil {
			log.Fatal("no encoding named ", name)
		}
		var units []string
		for upper := 128; upper < 256; upper++ {
			decoded, err := encoding.NewDecoder().Bytes([]byte{byte(upper)})
			char, size := utf8.DecodeRune(decoded)
			if err != nil || size != len(decoded) || char > 0xffff {
				log.Fatalf("%s: byte %#x is not one character: %v", name, upper, err)
			}
			units = append(units, fmt.Sprintf("%#x", char))
		}
		fmt.Fprintf(&tables, "\npriv const %s: [u16; 128] = [\n%s]\n", constant, lines(units))
	}
	return `// SPDX-FileCopyrightText: Copyright 2009 The Go Authors.
// SPDX-License-Identifier: BSD-3-Clause
// Written by cmd/tables from the tables of Go.
namespace miniflux_blood.charset

// MINIFLUX-BLOOD-PATCH-5

/// The upper half of the encodings with one byte for each character, from the WHATWG Encoding Standard.
/// 0xfffd stands for a byte that the encoding does not use.
priv fn table(label: str) -> Option<[u16; 128]> {
    match label {
` + single.String() + `        _ => .None,
    }
}

priv fn wide(label: str) -> Option<Wide> {
    match label {
` + wide.String() + "        _ => .None,\n    }\n}\n" + tables.String()
}

// arm writes the line of a match that gives the value for any of the labels.
func arm(labels []string, value string) string {
	slices.Sort(labels)
	var text strings.Builder
	line := "        " + labels[0]
	for _, label := range labels[1:] {
		if len(line)+len(label)+3 > lineWidth-8 {
			text.WriteString(line + "\n")
			line = "       "
		}
		line += " | " + label
	}
	return fmt.Sprintf("%s%s => .Some(%s),\n", text.String(), line, value)
}

func xmlTables() string {
	var entities []string
	for _, name := range slices.Sorted(maps.Keys(xml.HTMLEntity)) {
		entities = append(entities, strconv.Quote(name))
	}
	start, rest := nameRanges("first"), nameRanges("second")
	return fmt.Sprintf(`// SPDX-FileCopyrightText: Copyright 2009 The Go Authors.
// SPDX-License-Identifier: BSD-3-Clause
// Written by cmd/tables from the tables of Go.
namespace miniflux_blood.xml

/// Characters outside of ASCII that can start a name: Letter in appendix B of XML 1.0, fourth edition.
priv const NAME_START: [(u32, u32); %d] = [
%s]

/// Characters outside of ASCII that can only follow in a name: CombiningChar, Digit and Extender in the same appendix.
priv const NAME_REST: [(u32, u32); %d] = [
%s]

/// The character entities of HTML 4. Feeds use them without declaring them.
priv const HTML_ENTITIES: [str; %d] = [
%s]
`, len(start), lines(start), len(rest), lines(rest), len(entities), lines(entities))
}

func textTables() string {
	printable := rangesOf(strconv.IsPrint)
	letters := rangesOf(func(char rune) bool { return unicode.IsLetter(char) || unicode.IsNumber(char) })
	return fmt.Sprintf(`// SPDX-FileCopyrightText: Copyright 2009 The Go Authors.
// SPDX-License-Identifier: BSD-3-Clause
// Written by cmd/tables from the tables of Go.
namespace miniflux_blood.text

/// Characters that Go prints as they are.
priv const PRINTABLE: [(u32, u32); %d] = [
%s]

/// Letters and numbers.
priv const LETTERS_AND_NUMBERS: [(u32, u32); %d] = [
%s]
`, len(printable), lines(printable), len(letters), lines(letters))
}

// patternTables writes the names in the form that regexp looks for: without spaces, hyphens and underscores, and with a
// capital first.
func patternTables() string {
	names := []string{"Any", "Assigned", "ASCII"}
	names = slices.AppendSeq(names, maps.Keys(unicode.Categories))
	names = slices.AppendSeq(names, maps.Keys(unicode.CategoryAliases))
	names = slices.AppendSeq(names, maps.Keys(unicode.Scripts))
	var groups []string
	for _, name := range names {
		if _, err := regexp.Compile(`\p{` + name + `}`); err != nil {
			log.Fatal(err)
		}
		name = strings.NewReplacer("_", "", "-", "", " ", "").Replace(name)
		groups = append(groups, strconv.Quote(strings.ToUpper(name[:1])+strings.ToLower(name[1:])))
	}
	slices.Sort(groups)
	groups = slices.Compact(groups)
	return fmt.Sprintf(`// SPDX-FileCopyrightText: Copyright 2009 The Go Authors.
// SPDX-License-Identifier: BSD-3-Clause
// Written by cmd/tables from the tables of Go.
namespace miniflux_blood.pattern

/// The names of categories and scripts in \p{...}, in order.
priv const UNICODE_GROUPS: [str; %d] = [
%s]
`, len(groups), lines(groups))
}

// rangesOf returns the characters that have a property.
func rangesOf(has func(rune) bool) []string {
	var texts []string
	for from := rune(0); from <= unicode.MaxRune; from++ {
		if !has(from) {
			continue
		}
		to := from
		for to < unicode.MaxRune && has(to+1) {
			to++
		}
		texts = append(texts, fmt.Sprintf("(%#x, %#x)", from, to))
		from = to
	}
	return texts
}

// nameRanges reads an unexported range table of encoding/xml, and joins ranges that touch.
func nameRanges(variable string) []string {
	type span struct{ from, to int64 }
	var spans []span
	ast.Inspect(value(packageDir("encoding/xml"), variable), func(node ast.Node) bool {
		literal, ok := node.(*ast.CompositeLit)
		if !ok || len(literal.Elts) != 3 {
			return true
		}
		var numbers [3]int64
		for i, element := range literal.Elts {
			if _, nested := element.(*ast.CompositeLit); nested {
				return true
			}
			// Some ranges have a difference such as 0x3005 - 0x20E1 as their step.
			number, err := types.Eval(token.NewFileSet(), nil, token.NoPos, types.ExprString(element))
			if err != nil {
				log.Fatal(err)
			}
			value, exact := constant.Int64Val(number.Value)
			if !exact {
				log.Fatal("no number: ", types.ExprString(element))
			}
			numbers[i] = value
		}
		for at := numbers[0]; at <= numbers[1]; at += numbers[2] {
			if numbers[2] == 1 {
				spans = append(spans, span{at, numbers[1]})
				break
			}
			spans = append(spans, span{at, at})
		}
		return false
	})
	slices.SortFunc(spans, func(a, b span) int { return int(a.from - b.from) })
	var joined []span
	for _, next := range spans {
		if last := len(joined) - 1; last >= 0 && next.from <= joined[last].to+1 {
			joined[last].to = max(joined[last].to, next.to)
		} else {
			joined = append(joined, next)
		}
	}
	var texts []string
	for _, span := range joined {
		if span.to >= utf8.RuneSelf {
			texts = append(texts, fmt.Sprintf("(%#x, %#x)", span.from, span.to))
		}
	}
	return texts
}

func packageDir(path string) string {
	found, err := build.Import(path, ".", build.FindOnly)
	if err != nil {
		log.Fatal(err)
	}
	return found.Dir
}

func mapKeys(dir, variable string) []string {
	var keys []string
	for _, element := range value(dir, variable).(*ast.CompositeLit).Elts {
		key, err := strconv.Unquote(element.(*ast.KeyValueExpr).Key.(*ast.BasicLit).Value)
		if err != nil {
			log.Fatal(err)
		}
		keys = append(keys, key)
	}
	return keys
}

// value finds what a package-level variable starts with.
func value(dir, variable string) ast.Expr {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		log.Fatal(err)
	}
	for _, path := range files {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			log.Fatal(err)
		}
		for _, declaration := range file.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range general.Specs {
				if values, ok := spec.(*ast.ValueSpec); ok && values.Names[0].Name == variable && len(values.Values) == 1 {
					return values.Values[0]
				}
			}
		}
	}
	log.Fatalf("no %s in %s", variable, dir)
	return nil
}

func lines(items []string) string {
	var text strings.Builder
	line := "   "
	for _, item := range items {
		if len(line)+len(item)+2 > lineWidth {
			text.WriteString(line + "\n")
			line = "   "
		}
		line += " " + item + ","
	}
	return text.String() + line + "\n"
}
