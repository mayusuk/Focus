// Package ghcli runs the GitHub CLI, gh, for Focus's tracker and code host
// (plan.md K9: gh with --json, and gh api graphql, on the developer's own
// login). It puts a deadline on every call, and turns gh's failures into
// typed errors that say what to do (spikes/FINDINGS.md, R5's error table).
//
// The Runner interface is the one place a process starts, so tests replay
// recorded output through a RunnerFunc instead.
package ghcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// DefaultTimeout bounds a gh call when the Client sets no timeout of its own.
// Hooks pass a shorter one (plan.md R9: a 5-second limit inside hooks).
const DefaultTimeout = 30 * time.Second

// Result is what one gh call printed, and how it exited.
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// Runner runs gh with args. It returns an error only when gh could not run
// to its end: it is not installed, or ctx ended first. A gh that ran and
// exited non-zero is a Result with that ExitCode and a nil error.
type Runner interface {
	Run(ctx context.Context, args []string) (Result, error)
}

// RunnerFunc lets a function, such as a test's replay of recorded output,
// be a Runner.
type RunnerFunc func(ctx context.Context, args []string) (Result, error)

// Run calls f.
func (f RunnerFunc) Run(ctx context.Context, args []string) (Result, error) { return f(ctx, args) }

// Exec runs the real gh.
type Exec struct {
	// Bin is the gh binary; empty means "gh" on PATH.
	Bin string
}

// Run starts gh, waits for it, and returns what it printed. gh is told never
// to prompt and never to check for updates, since nobody reads its terminal.
func (e Exec) Run(ctx context.Context, args []string) (Result, error) {
	bin := e.Bin
	if bin == "" {
		bin = "gh"
	}
	var out, errb bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "GH_SPINNER_DISABLED=1")
	// A child gh started that still holds the pipes must not keep Run waiting
	// past the deadline.
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	res := Result{Stdout: out.Bytes(), Stderr: errb.Bytes()}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
		return res, nil
	case errors.As(err, &exit):
		res.ExitCode = exit.ExitCode()
		return res, nil
	}
	return res, err
}

// Client runs gh through a Runner with a deadline, and classifies failures.
type Client struct {
	Runner Runner
	// Timeout bounds each call; zero means DefaultTimeout.
	Timeout time.Duration
}

// New returns a Client that runs the real gh.
func New() *Client { return &Client{Runner: Exec{}} }

// Run runs gh with args. When gh exits non-zero, or cannot run, the error is
// an *Error saying what went wrong and how to fix it; the Result still holds
// whatever gh printed.
func (c *Client) Run(ctx context.Context, args ...string) (Result, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := c.Runner.Run(ctx, args)
	if err != nil {
		return res, runError(err, timeout)
	}
	if res.ExitCode != 0 {
		return res, Classify(nil, res)
	}
	return res, nil
}

// runError turns a gh that could not run to its end into an *Error.
func runError(err error, timeout time.Duration) error {
	switch {
	case errors.Is(err, exec.ErrNotFound), errors.Is(err, os.ErrNotExist):
		return &Error{Kind: NotInstalled, Message: "gh is not installed",
			Fix: "install the GitHub CLI (brew install gh), then run gh auth login", Detail: err.Error()}
	case errors.Is(err, context.DeadlineExceeded):
		return &Error{Kind: Timeout, Message: fmt.Sprintf("gh did not answer within %s", timeout),
			Fix: "check your internet connection; Focus tries again later"}
	case errors.Is(err, context.Canceled):
		return err
	}
	return &Error{Kind: Other, Message: "gh could not run", Detail: err.Error()}
}

// Vars are a GraphQL query's variables. Strings go to gh with -f; numbers
// and booleans with -F, so GitHub gets them typed and a string, such as a
// page cursor, is never turned into a number.
type Vars map[string]any

// GraphQLArgs builds the gh api graphql argument list for query and vars,
// with the variables in name order.
func GraphQLArgs(query string, vars Vars) []string {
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
	return args
}

// GraphQL runs one gh api graphql call and decodes its data into out. gh
// exits 1 and prints the response body on stdout when the API returns
// errors, so the body's errors array is read before stderr.
func (c *Client) GraphQL(ctx context.Context, query string, vars Vars, out any) error {
	res, err := c.Run(ctx, GraphQLArgs(query, vars)...)
	var body struct {
		Data   json.RawMessage `json:"data"`
		Errors []GraphQLError  `json:"errors"`
	}
	decodeErr := json.Unmarshal(res.Stdout, &body)
	if len(body.Errors) > 0 {
		return Classify(body.Errors, res)
	}
	if err != nil {
		return err
	}
	if decodeErr != nil {
		return &Error{Kind: Other, Message: "gh api graphql printed an unreadable response", Detail: decodeErr.Error()}
	}
	if err := json.Unmarshal(body.Data, out); err != nil {
		return &Error{Kind: Other, Message: "gh api graphql returned unexpected data", Detail: err.Error()}
	}
	return nil
}

// Login returns the login of the account gh uses, such as "octocat".
func (c *Client) Login(ctx context.Context) (string, error) {
	res, err := c.Run(ctx, "api", "user", "--jq", ".login")
	if err != nil {
		return "", err
	}
	login := strings.TrimSpace(string(res.Stdout))
	if login == "" {
		return "", &Error{Kind: Other, Message: "gh api user gave no login"}
	}
	return login, nil
}
