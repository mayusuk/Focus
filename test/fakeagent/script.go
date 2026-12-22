package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// step is one line of a script.
type step struct {
	// Line is the step's line number in the script, from 1.
	Line int
	// Op is the step's name, such as "tool" or "ask".
	Op string
	// Arg is the rest of the line: a tool name, question text or limit
	// kind. N is the number for crash and sleep.
	Arg string
	N   int
}

// limitMessages are the StopFailure error types a limit step takes, each
// with the error_details and last_assistant_message of its recorded payload
// in internal/agent/claude/testdata/hooks/.
var limitMessages = map[string]struct{ details, message string }{
	"rate_limit":            {"429 Too Many Requests", "API Error: Rate limit reached"},
	"authentication_failed": {"401 Unauthorized", "API Error: OAuth token has expired"},
	"billing_error":         {"", "API Error: Credit balance is too low"},
	"server_error":          {"529 Overloaded", "API Error: Overloaded"},
}

// argKinds says what each step takes after its name.
const (
	argNone = iota
	argWord
	argText
	argNumber
)

var ops = map[string]int{
	"prompt":     argNone,
	"tool":       argWord,
	"ask":        argText,
	"permission": argWord,
	"limit":      argWord,
	"crash":      argNumber,
	"exit":       argNone,
	"commit":     argNone,
	"push":       argNone,
	"done":       argNone,
	"sleep":      argNumber,
	"wait":       argNone,
	"nohooks":    argNone,
}

// parseScriptFile reads and parses the script at path. Its errors name the
// file and line.
func parseScriptFile(path string) ([]step, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseScript(path, f)
}

// parseScript parses a script: one step per line, blank lines and lines
// starting with "#" skipped. Any problem is an error of the form
// "name:line: problem".
func parseScript(name string, r io.Reader) ([]step, error) {
	var steps []step
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		st, err := parseStep(line)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", name, n, err)
		}
		st.Line = n
		steps = append(steps, st)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return steps, nil
}

func parseStep(line string) (step, error) {
	op, rest, _ := strings.Cut(line, " ")
	rest = strings.TrimSpace(rest)
	kind, ok := ops[op]
	if !ok {
		return step{}, fmt.Errorf("unknown step %q", op)
	}
	st := step{Op: op, Arg: rest}
	switch kind {
	case argNone:
		if rest != "" {
			return step{}, fmt.Errorf("%s takes nothing after it, got %q", op, rest)
		}
	case argWord:
		if rest == "" || strings.ContainsAny(rest, " \t") {
			return step{}, fmt.Errorf("%s takes one word, got %q", op, rest)
		}
	case argText:
		if rest == "" {
			return step{}, fmt.Errorf("%s needs text", op)
		}
	case argNumber:
		n, err := strconv.Atoi(rest)
		if err != nil {
			return step{}, fmt.Errorf("%s takes a whole number, got %q", op, rest)
		}
		st.N = n
	}
	switch op {
	case "limit":
		if _, ok := limitMessages[rest]; !ok {
			return step{}, fmt.Errorf("unknown limit kind %q (want rate_limit, authentication_failed, billing_error or server_error)", rest)
		}
	case "crash":
		if st.N < 1 || st.N > 255 {
			return step{}, fmt.Errorf("crash takes an exit code from 1 to 255, got %d", st.N)
		}
	case "sleep":
		if st.N < 0 {
			return step{}, fmt.Errorf("sleep takes milliseconds of 0 or more, got %d", st.N)
		}
	}
	return st, nil
}
