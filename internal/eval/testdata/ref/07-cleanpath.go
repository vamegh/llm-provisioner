package task

import "strings"

func Clean(p string) string {
	abs := strings.HasPrefix(p, "/")
	trail := strings.HasSuffix(p, "/")
	var out []string
	for _, e := range strings.Split(p, "/") {
		switch e {
		case "", ".":
		case "..":
			switch {
			case len(out) > 0 && out[len(out)-1] != "..":
				out = out[:len(out)-1]
			case abs:
			default:
				out = append(out, "..")
			}
		default:
			out = append(out, e)
		}
	}
	r := strings.Join(out, "/")
	if abs {
		r = "/" + r
	}
	if r == "" {
		return "."
	}
	if trail && r != "/" {
		r += "/"
	}
	return r
}
