package github

import (
	"bytes"
	"net/url"
	"regexp"
	"strings"
)

// LogLines is how many of a failed check's last log lines FailedCheckLog
// keeps: enough for an agent to see the failure, and small enough to paste.
const LogLines = 200

// actionsRun is a GitHub Actions run, and the job in it when the URL names
// one, from a check's details URL.
type actionsRun struct {
	Repo string // owner/name, or host/owner/name off github.com, for gh --repo
	Run  string
	Job  string // empty when the URL names no job
}

// parseActionsURL reads a GitHub Actions check's details URL:
// https://github.com/<owner>/<name>/actions/runs/<run>[/job/<job>], with
// anything after it. Any other URL is not from Actions.
func parseActionsURL(raw string) (actionsRun, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return actionsRun{}, false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 5 || parts[0] == "" || parts[1] == "" || parts[2] != "actions" || parts[3] != "runs" || !number(parts[4]) {
		return actionsRun{}, false
	}
	r := actionsRun{Repo: parts[0] + "/" + parts[1], Run: parts[4]}
	if host := strings.ToLower(u.Host); host != "github.com" && host != "www.github.com" {
		r.Repo = u.Host + "/" + r.Repo
	}
	if len(parts) >= 7 && parts[5] == "job" && number(parts[6]) {
		r.Job = parts[6]
	}
	return r, true
}

func number(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// Tail returns log's last n lines, made safe to paste, and how many lines
// log had. A last line without a newline counts; the newline that ends log
// doesn't start another.
func Tail(log []byte, n int) (lines []string, total int) {
	log = bytes.TrimPrefix(log, []byte("\ufeff"))
	log = bytes.TrimSuffix(log, []byte("\n"))
	if len(log) == 0 {
		return nil, 0
	}
	all := bytes.Split(log, []byte("\n"))
	total = len(all)
	if total > n {
		all = all[total-n:]
	}
	lines = make([]string, len(all))
	for i, l := range all {
		lines[i] = Clean(string(l))
	}
	return lines, total
}

// escapes are terminal escape sequences: CSI (colours, cursor moves), OSC
// (titles, links) and the two-byte ones.
var escapes = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)?|\x1b[@-Z\\\\-_]")

// Clean makes one log line safe to paste into an agent's terminal: it drops
// terminal escape sequences, which a tool's coloured output leaves in the
// log and which the agent's input would read as keys, and every other
// control character but tab.
func Clean(line string) string {
	line = escapes.ReplaceAllString(line, "")
	return strings.Map(func(r rune) rune {
		if r == '\t' {
			return r
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return -1
		}
		return r
	}, line)
}
