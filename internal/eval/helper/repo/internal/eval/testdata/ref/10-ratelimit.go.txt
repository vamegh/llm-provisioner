package task

func Allow(times []int, limit, window int) []bool {
	var out []bool
	var ok []int
	for _, t := range times {
		if limit <= 0 {
			out = append(out, false)
			continue
		}
		if window <= 0 {
			out = append(out, true)
			continue
		}
		n := 0
		for _, a := range ok {
			if a > t-window && a <= t {
				n++
			}
		}
		if n < limit {
			ok = append(ok, t)
			out = append(out, true)
		} else {
			out = append(out, false)
		}
	}
	return out
}
