package sys

import (
	"os"
	"os/exec"
	"strings"
	"time"
)

func ContainsStr(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

var Version = "dev" // set by build.sh from the git tag

func NowStamp() string { return time.Now().Format("20060102-150405") }

func OrNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func CmdWithStdin(stdin string, name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.Stdin = strings.NewReader(stdin)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	return c
}

func OutBoth(name string, args ...string) string {
	b, _ := exec.Command(name, args...).CombinedOutput()
	return string(b)
}

func FirstLines(s string, n int) string {
	l := strings.Split(s, "\n")
	if len(l) > n {
		l = l[:n]
	}
	return strings.Join(l, "\n")
}
