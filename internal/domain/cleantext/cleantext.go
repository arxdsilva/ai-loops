// Package cleantext makes text written by strangers, tickets and agents safe
// to print: it must not drive the terminal it is read in, nor add a line that
// passes for one of the program's own.
package cleantext

import (
	"strings"
	"unicode"
)

var lineSeps = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u2028", "\n", "\u2029", "\n", "\u0085", "\n", "\v", "\n", "\f", "\n")

// Text makes line breaks plain "\n" and drops every control and format
// character but that and the tab. Everything else is kept as it is.
func Text(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return -1
		}
		return r
	}, lineSeps.Replace(s))
}

// Line is Text on one line: a line break or a tab is a space.
func Line(s string) string {
	return strings.NewReplacer("\n", " ", "\t", " ").Replace(Text(s))
}

// Words is Text on one line with one space between its words and none around
// them.
func Words(s string) string {
	return strings.Join(strings.Fields(Text(s)), " ")
}
