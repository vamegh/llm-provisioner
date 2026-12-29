package status

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Log levels of a journal line.
const (
	lvDebug = -1
	lvInfo  = 0
	lvWarn  = 1
	lvError = 2
)

type logLine struct {
	T     time.Time
	Level int
	Text  string
}

var (
	lemondStampRe = regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d(\.\d+)? `) // lemond's own time stamp
	lemondTagRe   = regexp.MustCompile(`^\[(\w+)\] `)                              // [Info] [Warn] [Error]
	// a llama-server line passed on by lemond: "(Process) 4465.22.194.759 I slot ..." (its uptime and level letter)
	llamaLevelRe = regexp.MustCompile(`^(\([\w.]+\) )\d+\.\d+\.\d+\.\d+ ([DIWE]) `)
)

// parseJournal reads `journalctl -o short-unix` output; lines it cannot read ("-- No entries --") are left out.
func parseJournal(out string) []logLine {
	var l []logLine
	for _, s := range strings.Split(out, "\n") {
		if x, ok := parseJournalLine(s); ok {
			l = append(l, x)
		}
	}
	return l
}

// parseJournalLine reads "<unix time> <host> lemond[pid]: <message>". The message loses lemond's time stamp, the
// [Info] tag and llama-server's uptime stamp (the view shows one time); [Warn] and [Error] stay as words so the
// level is visible without colours.
func parseJournalLine(s string) (logLine, bool) {
	ts, rest, ok := strings.Cut(strings.TrimSpace(s), " ")
	if !ok {
		return logLine{}, false
	}
	sec, err := strconv.ParseFloat(ts, 64)
	if err != nil {
		return logLine{}, false
	}
	var msg string
	if i := strings.Index(rest, "]: "); i >= 0 {
		msg = rest[i+3:]
	} else if i := strings.Index(rest, ": "); i >= 0 { // no pid in the identifier
		msg = rest[i+2:]
	} else {
		return logLine{}, false
	}
	msg = lemondStampRe.ReplaceAllString(msg, "")
	lv := lvInfo
	if m := lemondTagRe.FindStringSubmatch(msg); m != nil {
		switch strings.ToLower(m[1]) {
		case "warn", "warning":
			lv = lvWarn
		case "error", "fatal", "critical":
			lv = lvError
		case "debug", "trace":
			lv = lvDebug
		}
		if lv == lvInfo || lv == lvDebug {
			msg = msg[len(m[0]):]
		}
	}
	if m := llamaLevelRe.FindStringSubmatch(msg); m != nil {
		switch m[2] {
		case "W":
			lv = max(lv, lvWarn)
		case "E":
			lv = lvError
		}
		msg = m[1] + msg[len(m[0]):]
	}
	return logLine{T: time.Unix(0, int64(sec*1e9)), Level: lv, Text: msg}, true
}
