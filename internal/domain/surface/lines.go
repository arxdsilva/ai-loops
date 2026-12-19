package surface

import (
	"regexp"
	"strings"
)

var (
	// A fence is indented by at most three spaces; the text after opening
	// backticks holds none, or it is inline code.
	fenceRe = regexp.MustCompile("^ {0,3}(```+[^`]*|~~~+.*)$")
)

// hider follows the parts of the file that a reader does not see: fenced
// blocks and HTML comments.
type hider struct {
	fence   string // the marker that opened the block, "" = none
	comment bool
	since   int // line of the open block or comment
}

// readable returns the trimmed lines outside fences and comments with their
// numbers, and a problem when a fence or a comment is never closed: the rest
// of the file would be hidden.
func readable(text string) (lines []problem, unclosed problem) {
	var h hider
	for i, raw := range strings.Split(text, "\n") {
		raw = strings.TrimRight(raw, "\r")
		if s, ok := h.visible(i+1, raw); ok {
			lines = append(lines, problem{i + 1, strings.TrimSpace(s)})
		}
	}
	switch {
	case h.fence != "":
		unclosed = problem{h.since, "the fenced block that starts here is never closed"}
	case h.comment:
		unclosed = problem{h.since, "the comment that starts here is never closed"}
	}
	return lines, unclosed
}

// visible is what of line n a reader sees; ok is false for a line that is
// hidden as a whole.
func (h *hider) visible(n int, line string) (string, bool) {
	if h.fence != "" {
		if rest, ok := strings.CutPrefix(strings.TrimLeft(line, " "), h.fence); ok && strings.Trim(rest, h.fence[:1]+" \t") == "" {
			h.fence = ""
		}
		return "", false
	}
	if !h.comment && fenceRe.MatchString(line) {
		t := strings.TrimLeft(line, " ")
		h.fence, h.since = t[:len(t)-len(strings.TrimLeft(t, t[:1]))], n
		return "", false
	}
	out, hid := "", h.comment
	for line != "" {
		if h.comment {
			_, after, ok := strings.Cut(line, "-->")
			if !ok {
				break
			}
			h.comment, line = false, after
			continue
		}
		before, after, ok := strings.Cut(line, "<!--")
		out += before
		if !ok {
			break
		}
		hid, line = true, after
		if rest, empty := cutEmptyComment(after); empty {
			line = rest
			continue
		}
		h.comment, h.since = true, n
	}
	return out, !hid || strings.TrimSpace(out) != ""
}

// cutEmptyComment handles <!--> and <!--->, which are whole comments.
func cutEmptyComment(after string) (string, bool) {
	if rest, ok := strings.CutPrefix(after, ">"); ok {
		return rest, true
	}
	return strings.CutPrefix(after, "->")
}
