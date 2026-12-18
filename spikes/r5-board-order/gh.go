package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
)

// ghRunner runs gh with args and returns what it wrote to stdout and stderr.
// err is non-nil when gh could not start or exited non-zero; gh api graphql
// still prints the response body to stdout when the API returned errors, so
// callers look at stdout before they look at err.
type ghRunner func(ctx context.Context, args ...string) (stdout, stderr []byte, err error)

func execGH(ctx context.Context, args ...string) ([]byte, []byte, error) {
	var out, errb bytes.Buffer
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.Bytes(), errb.Bytes(), err
}

// ErrorKind names the gh failures Focus must explain (FR-043).
type ErrorKind int

const (
	ErrOther ErrorKind = iota
	ErrGHMissing
	ErrNotLoggedIn
	ErrBadCredentials
	ErrMissingScope
	ErrOwnerNotFound
	ErrBoardNotFound
)

// GHError is a gh failure turned into a message that says what to do.
type GHError struct {
	Kind   ErrorKind
	Detail string // what gh or the API said, trimmed
	Fix    string // what the developer should run or check
	what   string
}

func (e *GHError) Error() string {
	msg := e.what
	if e.Fix != "" {
		msg += ": " + e.Fix
	}
	if e.Detail != "" && e.Kind != ErrNotLoggedIn {
		msg += " (gh said: " + e.Detail + ")"
	}
	return msg
}

func isKind(err error, k ErrorKind) bool {
	var ge *GHError
	return errors.As(err, &ge) && ge.Kind == k
}

// gqlError is one entry of a GraphQL response's errors array.
type gqlError struct {
	Type    string `json:"type"`
	Path    []any  `json:"path"`
	Message string `json:"message"`
}

func (g gqlError) pathString() string {
	parts := make([]string, len(g.Path))
	for i, p := range g.Path {
		parts[i] = fmt.Sprint(p)
	}
	return strings.Join(parts, ".")
}

// classifyGH turns a failed gh call into a GHError. gqlErrs are the errors
// from the response body, if it had any.
func classifyGH(gqlErrs []gqlError, stderr []byte, runErr error) error {
	if errors.Is(runErr, exec.ErrNotFound) {
		return &GHError{Kind: ErrGHMissing, what: "gh is not installed", Fix: "install the GitHub CLI (brew install gh) and run gh auth login"}
	}
	for _, g := range gqlErrs {
		msg := strings.TrimSpace(g.Message)
		switch {
		case g.Type == "INSUFFICIENT_SCOPES" || strings.Contains(msg, "read:project"):
			return &GHError{Kind: ErrMissingScope, Detail: msg, what: "the gh login cannot read Projects boards", Fix: "run gh auth refresh -s read:project"}
		case g.Type == "NOT_FOUND" && len(g.Path) == 1:
			return &GHError{Kind: ErrOwnerNotFound, Detail: msg, what: fmt.Sprintf("no %s with that login", g.pathString())}
		case g.Type == "NOT_FOUND" && len(g.Path) >= 2 && fmt.Sprint(g.Path[1]) == "projectV2":
			return &GHError{Kind: ErrBoardNotFound, Detail: msg, what: "board not found", Fix: "check the board's owner and number in its URL (github.com/orgs/<owner>/projects/<number> or github.com/users/<owner>/projects/<number>), and that your gh login can see it"}
		}
	}
	text := strings.TrimSpace(string(stderr))
	low := strings.ToLower(text)
	// gh suggests gh auth login after a 401 too, so check for that first.
	switch {
	case strings.Contains(low, "bad credentials") || strings.Contains(low, "http 401"):
		return &GHError{Kind: ErrBadCredentials, Detail: text, what: "gh's login is no longer valid", Fix: "run gh auth login again"}
	case strings.Contains(low, "gh auth login") || strings.Contains(low, "not logged in"):
		return &GHError{Kind: ErrNotLoggedIn, Detail: text, what: "gh is not logged in", Fix: "run gh auth login, then gh auth refresh -s read:project"}
	case strings.Contains(low, "read:project"):
		return &GHError{Kind: ErrMissingScope, Detail: text, what: "the gh login cannot read Projects boards", Fix: "run gh auth refresh -s read:project"}
	}
	if len(gqlErrs) > 0 {
		var msgs []string
		for _, g := range gqlErrs {
			msgs = append(msgs, strings.TrimSpace(g.Message))
		}
		return &GHError{Kind: ErrOther, Detail: strings.Join(msgs, "; "), what: "GitHub returned an error"}
	}
	if text == "" && runErr != nil {
		text = runErr.Error()
	}
	return &GHError{Kind: ErrOther, Detail: text, what: "gh failed"}
}

// graphql runs one gh api graphql call and decodes its data into out.
// String variables go with -f; ints and bools with -F, which makes gh send
// them typed.
func graphql(ctx context.Context, gh ghRunner, query string, vars map[string]any, out any) error {
	args := []string{"api", "graphql", "-f", "query=" + query}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch v := vars[k].(type) {
		case string:
			args = append(args, "-f", k+"="+v)
		default:
			args = append(args, "-F", fmt.Sprintf("%s=%v", k, v))
		}
	}
	stdout, stderr, runErr := gh(ctx, args...)
	var resp struct {
		Data   json.RawMessage `json:"data"`
		Errors []gqlError      `json:"errors"`
	}
	decodeErr := json.Unmarshal(stdout, &resp)
	if runErr != nil || len(resp.Errors) > 0 {
		return classifyGH(resp.Errors, stderr, runErr)
	}
	if decodeErr != nil {
		return fmt.Errorf("gh api graphql: unreadable response: %v", decodeErr)
	}
	if err := json.Unmarshal(resp.Data, out); err != nil {
		return fmt.Errorf("gh api graphql: unexpected data: %v", err)
	}
	return nil
}
