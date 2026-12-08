package task

import (
	"errors"
	"strings"
)

func ParseKV(s string) (map[string]string, error) {
	out := map[string]string{}
	i := 0
	for i <= len(s) {
		// key: up to '=' or ';'
		j := i
		for j < len(s) && s[j] != '=' && s[j] != ';' {
			j++
		}
		key := strings.Trim(s[i:j], " \t")
		if j >= len(s) || s[j] == ';' { // bare key or empty piece
			if key != "" {
				if _, dup := out[key]; dup {
					return nil, errors.New("duplicate key " + key)
				}
				out[key] = "true"
			}
			i = j + 1
			continue
		}
		if key == "" {
			return nil, errors.New("empty key")
		}
		// value after '='
		k := j + 1
		for k < len(s) && (s[k] == ' ' || s[k] == '\t') {
			k++
		}
		var val string
		if k < len(s) && (s[k] == '"' || s[k] == '\'') {
			q := s[k]
			var b strings.Builder
			k++
			closed := false
			for k < len(s) {
				c := s[k]
				if c == '\\' && k+1 < len(s) {
					b.WriteByte(s[k+1])
					k += 2
					continue
				}
				if c == q {
					closed = true
					k++
					break
				}
				b.WriteByte(c)
				k++
			}
			if !closed {
				return nil, errors.New("unclosed quote")
			}
			for k < len(s) && (s[k] == ' ' || s[k] == '\t') {
				k++
			}
			if k < len(s) && s[k] != ';' {
				return nil, errors.New("text after the closing quote")
			}
			val = b.String()
		} else {
			e := k
			for e < len(s) && s[e] != ';' {
				e++
			}
			val = strings.Trim(s[k:e], " \t")
			k = e
		}
		if _, dup := out[key]; dup {
			return nil, errors.New("duplicate key " + key)
		}
		out[key] = val
		i = k + 1
	}
	return out, nil
}
