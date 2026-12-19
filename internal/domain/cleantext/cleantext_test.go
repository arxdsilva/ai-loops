package cleantext

import "testing"

func TestClean(t *testing.T) {
	for name, tc := range map[string]struct{ in, text, line, words string }{
		"plain":       {"a b", "a b", "a b", "a b"},
		"accents":     {"ação → ✓", "ação → ✓", "ação → ✓", "ação → ✓"},
		"escape":      {"a\x1b[2Jb\x07\x7f", "a[2Jb", "a[2Jb", "a[2Jb"},
		"c1, bidi":    {"a\u009b\u202eb\u200b", "ab", "ab", "ab"},
		"line breaks": {"a\r\nb\rc\u2028d\u2029e\u0085f\vg\fh", "a\nb\nc\nd\ne\nf\ng\nh", "a b c d e f g h", "a b c d e f g h"},
		"tab, spaces": {" a\t b \n", " a\t b \n", " a  b  ", "a b"},
		"empty":       {"", "", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Text(tc.in); got != tc.text {
				t.Errorf("Text = %q, want %q", got, tc.text)
			}
			if got := Line(tc.in); got != tc.line {
				t.Errorf("Line = %q, want %q", got, tc.line)
			}
			if got := Words(tc.in); got != tc.words {
				t.Errorf("Words = %q, want %q", got, tc.words)
			}
		})
	}
}
