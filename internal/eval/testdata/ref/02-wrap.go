package task

import "strings"

func Wrap(text string, width int) []string {
	if width < 1 {
		return nil
	}
	var pieces []string
	for _, w := range strings.Fields(text) {
		r := []rune(w)
		for len(r) > width {
			pieces = append(pieces, string(r[:width]))
			r = r[width:]
		}
		pieces = append(pieces, string(r))
	}
	var lines []string
	cur := ""
	for _, p := range pieces {
		switch {
		case cur == "":
			cur = p
		case len([]rune(cur))+1+len([]rune(p)) <= width:
			cur += " " + p
		default:
			lines = append(lines, cur)
			cur = p
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}
