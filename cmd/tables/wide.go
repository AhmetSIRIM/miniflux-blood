package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"log"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html/charset"
)

// wideNames are the encodings that the tables for one byte cannot hold, with their names in charset.blood.
var wideNames = map[string]string{
	"big5": "Big5", "euc-jp": "EucJp", "euc-kr": "EucKr", "gb18030": "Gb18030", "gbk": "Gbk", "iso-2022-jp": "Iso2022Jp",
	"replacement": "Replacement", "shift_jis": "ShiftJis", "utf-16be": "Utf16Be", "utf-16le": "Utf16Le", "utf-8": "Utf8",
}

// A wideTable has one row of characters for each lead byte, or for each row of the JIS standards.
type wideTable struct {
	name, label string
	rows, width int
	sequence    func(row, column int) []byte
}

var wideTablesOfGo = []wideTable{
	{"GBK", "gbk", 126, 190, func(row, column int) []byte {
		return []byte{byte(0x81 + row), skipping(0x40+column, 0x7f, 1)}
	}},
	{"BIG5", "big5", 126, 157, func(row, column int) []byte {
		return []byte{byte(0x81 + row), skipping(0x40+column, 0x7f, 0x22)}
	}},
	// Shift_JIS reaches more rows than the other encodings with the same table.
	{"JIS0208", "shift_jis", 120, 94, func(row, column int) []byte {
		lead := skipping(0x81+row/2, 0xa0, 0x40)
		if row%2 == 1 {
			return []byte{lead, byte(0x9f + column)}
		}
		return []byte{lead, skipping(0x40+column, 0x7f, 1)}
	}},
	{"JIS0212", "euc-jp", 94, 94, func(row, column int) []byte {
		return []byte{0x8f, byte(0xa1 + row), byte(0xa1 + column)}
	}},
	{"EUC_KR_LOW", "euc-kr", 70, 178, func(row, column int) []byte {
		trail := 0x41 + column
		if column >= 26 {
			trail += 6
		}
		if column >= 52 {
			trail += 6
		}
		return []byte{byte(0x81 + row), byte(trail)}
	}},
	{"EUC_KR_HIGH", "euc-kr", 56, 94, func(row, column int) []byte {
		return []byte{byte(0xc7 + row), byte(0xa1 + column)}
	}},
}

// skipping returns number, or number and gap if it is not below from.
func skipping(number, from, gap int) byte {
	if number >= from {
		number += gap
	}
	return byte(number)
}

func wideTables() string {
	var text strings.Builder
	text.WriteString(`// SPDX-FileCopyrightText: Copyright 2013 The Go Authors.
// SPDX-License-Identifier: BSD-3-Clause
// Written by cmd/tables from the tables of Go.
namespace miniflux_blood.charset

// MINIFLUX-BLOOD-PATCH-5

/// Where the characters of a run of four-byte sequences in GB18030 start: the number of the sequence, and the character.
`)
	runs := gb18030Runs()
	fmt.Fprintf(&text, "priv const GB18030_RUNS: [(u32, u32); %d] = [\n%s]\n", len(runs), lines(runs))
	for _, table := range wideTablesOfGo {
		var rows []string
		for row := range table.rows {
			var line strings.Builder
			for column := range table.width {
				char, size := utf8.DecodeRuneInString(decoded(table.label, table.sequence(row, column)))
				// Big5 has sequences for two characters, which are no part of the table.
				if size != len(decoded(table.label, table.sequence(row, column))) {
					char = utf8.RuneError
				}
				if char < utf8.RuneSelf || char != utf8.RuneError && !unicode.IsGraphic(char) {
					fmt.Fprintf(&line, `\u{%x}`, char)
				} else {
					line.WriteRune(char)
				}
			}
			rows = append(rows, line.String())
		}
		for strings.Trim(rows[len(rows)-1], "\ufffd") == "" {
			rows = rows[:len(rows)-1]
		}
		fmt.Fprintf(&text, "\npriv const %s_ROWS: [str; %d] = [\n    \"%s\",\n]\n", table.name, len(rows), strings.Join(rows, "\",\n    \""))
		size := len(rows) * table.width
		fmt.Fprintf(&text, "priv const %s: [u32; %d] = %s_table()\n", table.name, size, strings.ToLower(table.name))
		fmt.Fprintf(&text, "priv fn %s_table() -> [u32; %d] {\n    let table: [u32; %d] = [0xfffd; %d]\n    fill(mut table, %s_ROWS)\n    table\n}\n",
			strings.ToLower(table.name), size, size, size, table.name)
	}
	return text.String()
}

func gb18030Runs() []string {
	var runs []string
	previous := rune(-1)
	for number := range 39420 {
		char, _ := utf8.DecodeRuneInString(decoded("gb18030", gb18030Sequence(number)))
		if char != previous+1 {
			runs = append(runs, fmt.Sprintf("(%d, %#x)", number, char))
		}
		previous = char
	}
	return runs
}

func gb18030Sequence(number int) []byte {
	return []byte{byte(0x81 + number/12600), byte(0x30 + number/1260%10), byte(0x81 + number/10%126), byte(0x30 + number%10)}
}

// wideSums gives the test every pair of bytes as Go reads it, without a copy of the whole text.
func wideSums() string {
	var sums []string
	add := func(label, before string, text []byte) {
		sums = append(sums, fmt.Sprintf("    assert sum_of_pairs(%q, b\"%s\")? == \"%x\"\n", label, before, sha256.Sum256([]byte(decoded(label, text)))))
	}
	for _, label := range []string{"gbk", "gb18030", "big5", "euc-jp", "shift_jis", "euc-kr", "iso-2022-jp"} {
		add(label, "", pairs(""))
	}
	add("gb18030", `\x81\x30`, pairs("\x81\x30"))
	add("gb18030", `\x84\x31`, pairs("\x84\x31"))
	add("gb18030", `\xe3\x32`, pairs("\xe3\x32"))
	add("euc-jp", `\x8f`, pairs("\x8f"))
	for _, escape := range []string{"$B", "$(D", "(I"} {
		add("iso-2022-jp", `\x1b`+escape, pairs("\x1b"+escape))
	}
	return `// Written by cmd/tables from what Go reads.
namespace miniflux_blood.charset

test "every pair of bytes reads as in Go, alone and behind the start of a longer sequence" {
` + strings.Join(sums, "") + "}\n"
}

// pairs returns every pair of bytes with text before it, and with enough line breaks after it to end any sequence.
func pairs(before string) []byte {
	var text []byte
	for first := range 256 {
		for second := range 256 {
			text = append(text, before...)
			text = append(text, byte(first), byte(second), '\n', '\n', '\n')
		}
	}
	return text
}

func decoded(label string, text []byte) string {
	reader, err := charset.NewReaderLabel(label, strings.NewReader(string(text)))
	if err != nil {
		log.Fatal(err)
	}
	result, err := io.ReadAll(reader)
	if err != nil {
		log.Fatal(err)
	}
	return string(result)
}
