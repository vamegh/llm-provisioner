package task

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

func whole(s string) (int, bool) {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

func Bump(version, part string) (string, error) {
	core, pre, hasPre := strings.Cut(version, "-")
	rc := -1
	if hasPre {
		n, ok := strings.CutPrefix(pre, "rc.")
		if !ok {
			return "", errors.New("bad suffix")
		}
		v, good := whole(n)
		if !good {
			return "", errors.New("bad rc number")
		}
		rc = v
	}
	f := strings.Split(core, ".")
	if len(f) != 3 {
		return "", errors.New("need MAJOR.MINOR.PATCH")
	}
	var n [3]int
	for i, s := range f {
		v, ok := whole(s)
		if !ok {
			return "", errors.New("bad number " + s)
		}
		n[i] = v
	}
	ma, mi, pa := n[0], n[1], n[2]
	switch part {
	case "major":
		if rc >= 0 && mi == 0 && pa == 0 {
			return fmt.Sprintf("%d.0.0", ma), nil
		}
		return fmt.Sprintf("%d.0.0", ma+1), nil
	case "minor":
		if rc >= 0 && pa == 0 {
			return fmt.Sprintf("%d.%d.0", ma, mi), nil
		}
		return fmt.Sprintf("%d.%d.0", ma, mi+1), nil
	case "patch":
		if rc >= 0 {
			return fmt.Sprintf("%d.%d.%d", ma, mi, pa), nil
		}
		return fmt.Sprintf("%d.%d.%d", ma, mi, pa+1), nil
	case "rc":
		if rc >= 0 {
			return fmt.Sprintf("%d.%d.%d-rc.%d", ma, mi, pa, rc+1), nil
		}
		return fmt.Sprintf("%d.%d.%d-rc.0", ma, mi, pa+1), nil
	}
	return "", errors.New("unknown part")
}
