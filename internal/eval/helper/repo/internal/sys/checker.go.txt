package sys

import "fmt"

// Checker counts and prints the results of verify checks.
type Checker struct{ pass, warnN, failN int }

// Counts returns the number of passed, warned and failed checks.
func (v *Checker) Counts() (pass, warn, fail int) { return v.pass, v.warnN, v.failN }

func (v *Checker) Pass(f string, a ...any) {
	fmt.Printf("  %s[PASS]%s %s\n", CG, C0, fmt.Sprintf(f, a...))
	v.pass++
}
func (v *Checker) Warn(f string, a ...any) {
	fmt.Printf("  %s[WARN]%s %s\n", CY, C0, fmt.Sprintf(f, a...))
	v.warnN++
}
func (v *Checker) Fail(f string, a ...any) {
	fmt.Printf("  %s[FAIL]%s %s\n", CR, C0, fmt.Sprintf(f, a...))
	v.failN++
}

func OrStr(a, b string) string {
	if a == "" {
		return b
	}
	return a
}

// OrFloat is a, or b when a is 0.
func OrFloat(a, b float64) float64 {
	if a == 0 {
		return b
	}
	return a
}
