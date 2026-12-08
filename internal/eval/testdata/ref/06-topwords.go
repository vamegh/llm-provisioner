package task

import (
	"sort"
	"strings"
)

func TopWords(text string, k int) []string {
	if k <= 0 {
		return nil
	}
	words := strings.FieldsFunc(text, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') })
	n := map[string]int{}
	for _, w := range words {
		n[strings.ToLower(w)]++
	}
	var l []string
	for w := range n {
		l = append(l, w)
	}
	sort.Slice(l, func(i, j int) bool {
		if n[l[i]] != n[l[j]] {
			return n[l[i]] > n[l[j]]
		}
		return l[i] < l[j]
	})
	if len(l) > k {
		l = l[:k]
	}
	return l
}
