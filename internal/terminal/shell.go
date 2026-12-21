package terminal

import "strings"

// shellSafe are the bytes a word may hold and still need no quotes.
const shellSafe = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./=:@%+,"

// ShellQuote quotes s as one word for a POSIX shell, leaving words of safe
// bytes alone so the typed command stays readable.
func ShellQuote(s string) string {
	if s != "" && strings.Trim(s, shellSafe) == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ShellJoin quotes each word and joins them with spaces into one command
// line. The first word is always quoted when it starts with "-", so the line
// never reads as an option to osascript, which takes it as an argument.
func ShellJoin(words ...string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = ShellQuote(w)
		if i == 0 && strings.HasPrefix(q[i], "-") {
			q[i] = "'" + w + "'"
		}
	}
	return strings.Join(q, " ")
}
