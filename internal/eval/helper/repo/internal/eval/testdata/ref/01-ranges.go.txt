package task

import (
	"errors"
	"sort"
	"strconv"
	"strings"
)

func num(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("empty number")
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, errors.New("not a number: " + s)
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n > 10000 {
		return 0, errors.New("out of range: " + s)
	}
	return n, nil
}

func ParseRanges(s string) ([]int, error) {
	if strings.TrimSpace(s) == "" {
		return []int{}, nil
	}
	seen := map[int]bool{}
	for _, it := range strings.Split(s, ",") {
		it = strings.TrimSpace(it)
		if it == "" {
			return nil, errors.New("empty item")
		}
		parts := strings.Split(it, "-")
		switch len(parts) {
		case 1:
			n, err := num(parts[0])
			if err != nil {
				return nil, err
			}
			seen[n] = true
		case 2:
			a, err := num(parts[0])
			if err != nil {
				return nil, err
			}
			b, err := num(parts[1])
			if err != nil {
				return nil, err
			}
			if a > b {
				return nil, errors.New("inverted range")
			}
			for i := a; i <= b; i++ {
				seen[i] = true
			}
		default:
			return nil, errors.New("bad item: " + it)
		}
	}
	out := []int{}
	for n := range seen {
		out = append(out, n)
	}
	sort.Ints(out)
	return out, nil
}
