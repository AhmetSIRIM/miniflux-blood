package main

import (
	"fmt"
	"log"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// asciiGroup and scriptGroup mark the groups that are no set of categories.
const (
	asciiGroup  = 0x4000_0000
	scriptGroup = 0x8000_0000
)

// unicodeTables writes the category and the script of every character as the places where they change, so that each
// group of characters is made from two tables.
func unicodeTables() string {
	var categories []string
	for name := range unicode.Categories {
		if len(name) == 2 && name != "LC" {
			categories = append(categories, name)
		}
	}
	slices.Sort(categories)
	scripts := slices.Sorted(maps.Keys(unicode.Scripts))
	all := make([]int, unicode.MaxRune+1)
	for char := range all {
		all[char] = slices.IndexFunc(categories, func(name string) bool { return unicode.Is(unicode.Categories[name], rune(char)) })
	}

	groups := map[string]uint32{"Any": 1<<len(categories) - 1, "Ascii": asciiGroup}
	groups["Assigned"] = groups["Any"] &^ maskOf(all, unicode.Cn)
	for name, table := range unicode.Categories {
		groups[groupName(name)] = maskOf(all, table)
	}
	for name, category := range unicode.CategoryAliases {
		groups[groupName(name)] = maskOf(all, unicode.Categories[category])
	}
	for i, name := range scripts {
		groups[groupName(name)] = scriptGroup + uint32(i)
	}
	var names []string
	for _, name := range slices.Sorted(maps.Keys(groups)) {
		if _, err := regexp.Compile(`\p{` + name + `}`); err != nil {
			log.Fatal(err)
		}
		names = append(names, fmt.Sprintf("(%q, %#x)", name, groups[name]))
	}

	categoryRuns := changes(5, func(char rune) int { return all[char] })
	scriptRuns := changes(8, func(char rune) int {
		script := slices.IndexFunc(scripts, func(name string) bool { return unicode.Is(unicode.Scripts[name], char) })
		if script < 0 {
			return len(scripts)
		}
		return script
	})
	folds := foldRuns()
	return fmt.Sprintf(`// SPDX-FileCopyrightText: Copyright 2009 The Go Authors.
// SPDX-License-Identifier: BSD-3-Clause
// Written by cmd/tables from the tables of Go.
namespace miniflux_blood.unicode

/// The names of the groups in the form of group_named, in order. The lower bits are the categories of a group, unless it
/// has one of the two highest bits: then it is a script with this number, or ASCII.
priv const GROUPS: [(str, u32); %d] = [
%s]

/// Where the category changes: the first character times 32, and the number of the category.
priv const CATEGORY_CHANGES: [u32; %d] = [
%s]

/// Where the script changes: the first character times 256, and the number of the script. One more number is for characters
/// that are in none.
priv const SCRIPT_CHANGES: [u32; %d] = [
%s]

/// The next character that only differs in its case: the first and the last character of a run, how far apart they are, and
/// how far the next one is. The last of several such characters leads back to the first.
priv const FOLDS: [(u32, u32, u32, i32); %d] = [
%s]
`, len(names), lines(names), len(categoryRuns), lines(categoryRuns), len(scriptRuns), lines(scriptRuns), len(folds), lines(folds))
}

// groupName writes a name in the form that regexp looks for: without spaces, hyphens and underscores, and with a capital
// first.
func groupName(name string) string {
	name = strings.NewReplacer("_", "", "-", "", " ", "").Replace(name)
	return strings.ToUpper(name[:1]) + strings.ToLower(name[1:])
}

// maskOf returns the categories that a table consists of. `categories` holds the one of each character.
func maskOf(categories []int, table *unicode.RangeTable) uint32 {
	var inside, outside uint32
	for char, category := range categories {
		if unicode.Is(table, rune(char)) {
			inside |= 1 << category
		} else {
			outside |= 1 << category
		}
	}
	if inside&outside != 0 {
		log.Fatal("a group is no set of categories")
	}
	return inside
}

// changes returns each character whose value is another one than that of the character before, with the value in the lower
// bits.
func changes(bits int, value func(rune) int) []string {
	var texts []string
	last := -1
	for char := rune(0); char <= unicode.MaxRune; char++ {
		if now := value(char); now != last {
			if now < 0 || now >= 1<<bits {
				log.Fatalf("%#x: the value %d has no place", char, now)
			}
			texts = append(texts, "0x"+strconv.FormatInt(int64(char)<<bits|int64(now), 16))
			last = now
		}
	}
	return texts
}

func foldRuns() []string {
	type run struct{ from, to, step, distance rune }
	var runs []run
	for char := rune(0); char <= unicode.MaxRune; char++ {
		distance := unicode.SimpleFold(char) - char
		if distance == 0 {
			continue
		}
		isAdded := false
		// Upper and lower case often take turns, so the run before the last one can go on too.
		for i := len(runs) - 1; i >= max(0, len(runs)-2) && !isAdded; i-- {
			step := char - runs[i].to
			if runs[i].distance == distance && (step == runs[i].step || runs[i].from == runs[i].to && step <= 2) {
				runs[i].to, runs[i].step, isAdded = char, step, true
			}
		}
		if !isAdded {
			runs = append(runs, run{char, char, 1, distance})
		}
	}
	var texts []string
	for _, run := range runs {
		texts = append(texts, fmt.Sprintf("(%#x, %#x, %d, %d)", run.from, run.to, run.step, run.distance))
	}
	return texts
}
