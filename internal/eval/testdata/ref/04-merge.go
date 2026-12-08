package task

import "sort"

func Merge(in [][2]int) [][2]int {
	iv := make([][2]int, 0, len(in))
	for _, p := range in {
		if p[0] > p[1] {
			p[0], p[1] = p[1], p[0]
		}
		iv = append(iv, p)
	}
	sort.Slice(iv, func(i, j int) bool { return iv[i][0] < iv[j][0] })
	var out [][2]int
	for _, p := range iv {
		if n := len(out); n > 0 && p[0] <= out[n-1][1]+1 {
			if p[1] > out[n-1][1] {
				out[n-1][1] = p[1]
			}
			continue
		}
		out = append(out, p)
	}
	return out
}
