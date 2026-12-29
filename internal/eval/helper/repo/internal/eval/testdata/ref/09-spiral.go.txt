package task

func Spiral(rows, cols int) [][]int {
	if rows <= 0 || cols <= 0 {
		return nil
	}
	g := make([][]int, rows)
	for i := range g {
		g[i] = make([]int, cols)
	}
	top, bot, left, right := 0, rows-1, 0, cols-1
	n := 1
	for top <= bot && left <= right {
		for c := left; c <= right; c++ {
			g[top][c] = n
			n++
		}
		top++
		for r := top; r <= bot; r++ {
			g[r][right] = n
			n++
		}
		right--
		if top <= bot {
			for c := right; c >= left; c-- {
				g[bot][c] = n
				n++
			}
			bot--
		}
		if left <= right {
			for r := bot; r >= top; r-- {
				g[r][left] = n
				n++
			}
			left++
		}
	}
	return g
}
