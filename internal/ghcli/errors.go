package ghcli

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Kind names a gh failure Focus explains to the developer (FR-043).
type Kind int

const (
	// Other is any failure the kinds below don't cover.
	Other Kind = iota
	// NotInstalled: gh is not on PATH.
	NotInstalled
	// NotLoggedIn: gh has no login (it exits 4 and suggests gh auth login).
	NotLoggedIn
	// BadCredentials: gh's stored login was revoked or expired (HTTP 401).
	BadCredentials
	// InsufficientScopes: the login lacks a scope the call needs, such as
	// read:project for a Projects board.
	InsufficientScopes
	// NotFound: what the call names doesn't exist, or the login can't see it.
	NotFound
	// RateLimited: GitHub's primary or secondary rate limit was hit.
	RateLimited
	// Network: gh could not reach GitHub.
	Network
	// Timeout: gh did not finish within the call's deadline.
	Timeout
	// IssuesDisabled: the repository has GitHub Issues turned off, so it
	// has no issues to list or view.
	IssuesDisabled
)

var kindNames = map[Kind]string{
	Other:              "other",
	NotInstalled:       "not installed",
	NotLoggedIn:        "not logged in",
	BadCredentials:     "bad credentials",
	InsufficientScopes: "insufficient scopes",
	NotFound:           "not found",
	RateLimited:        "rate limited",
	Network:            "network",
	Timeout:            "timeout",
	IssuesDisabled:     "issues disabled",
}

func (k Kind) String() string { return kindNames[k] }

// Error is a gh failure turned into a message that says what to do.
type Error struct {
	Kind Kind
	// Message says what went wrong, in Focus's words.
	Message string
	// Fix says what the developer should run or check; may be empty.
	Fix string
	// Detail is what gh or the API said, trimmed.
	Detail string
	// Path is where in a GraphQL query the error is, such as
	// "owner.projectV2"; empty for other calls.
	Path string
	// Scope is the scope an InsufficientScopes error asks for.
	Scope string
}

func (e *Error) Error() string {
	msg := e.Message
	if e.Fix != "" {
		msg += ": " + e.Fix
	}
	if e.Detail != "" && e.Kind != NotLoggedIn {
		msg += " (gh said: " + e.Detail + ")"
	}
	return msg
}

// KindOf returns the Kind of err's *Error, or Other when it has none.
func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return Other
}

// IsKind says whether err is an *Error of kind k.
func IsKind(err error, k Kind) bool {
	var e *Error
	return errors.As(err, &e) && e.Kind == k
}

// GraphQLError is one entry of a GraphQL response's errors array.
type GraphQLError struct {
	Type    string `json:"type"`
	Path    []any  `json:"path"`
	Message string `json:"message"`
}

// PathString joins the error's path with dots, as "owner.projectV2".
func (g GraphQLError) PathString() string {
	parts := make([]string, len(g.Path))
	for i, p := range g.Path {
		parts[i] = fmt.Sprint(p)
	}
	return strings.Join(parts, ".")
}

// exitAuth is the code gh exits with when it needs a login.
const exitAuth = 4

// DefaultScope is the scope asked for when a scope error names none: reading
// a Projects board is the only call Focus makes that needs more than gh auth
// login grants.
const DefaultScope = "read:project"

var scopeInMessage = regexp.MustCompile(`scopes: \['([^']+)'`)

func scopeError(detail string) *Error {
	scope := DefaultScope
	if m := scopeInMessage.FindStringSubmatch(detail); m != nil {
		scope = m[1]
	}
	return &Error{Kind: InsufficientScopes, Message: "the gh login is missing the " + scope + " scope",
		Fix: "run gh auth refresh -s " + scope, Detail: detail, Scope: scope}
}

func rateLimitError(detail string) *Error {
	return &Error{Kind: RateLimited, Message: "GitHub's rate limit was reached",
		Fix: "wait a while; Focus tries again later", Detail: detail}
}

// networkHints are what gh, or Go's network stack under it, prints when
// GitHub can't be reached.
var networkHints = []string{
	"error connecting to",
	"check your internet connection",
	"dial tcp",
	"no such host",
	"connection refused",
	"connection reset",
	"network is unreachable",
	"i/o timeout",
	"tls handshake timeout",
	"timeout awaiting response headers",
}

// Classify turns a failed gh call into an *Error. gqlErrs are the errors
// array of a GraphQL response body, if it had one; they come first, since a
// GraphQL call that reached GitHub says more there than on stderr.
func Classify(gqlErrs []GraphQLError, res Result) *Error {
	for _, g := range gqlErrs {
		msg := strings.TrimSpace(g.Message)
		switch {
		case g.Type == "INSUFFICIENT_SCOPES":
			return scopeError(msg)
		case g.Type == "RATE_LIMITED" || g.Type == "RATE_LIMIT":
			return rateLimitError(msg)
		case g.Type == "NOT_FOUND":
			return &Error{Kind: NotFound, Message: "not found on GitHub", Detail: msg, Path: g.PathString()}
		}
	}
	if len(gqlErrs) > 0 {
		msgs := make([]string, len(gqlErrs))
		for i, g := range gqlErrs {
			msgs[i] = strings.TrimSpace(g.Message)
		}
		detail := strings.Join(msgs, "; ")
		if strings.Contains(strings.ToLower(detail), "rate limit") {
			return rateLimitError(detail)
		}
		return &Error{Kind: Other, Message: "GitHub returned an error", Detail: detail}
	}

	text := strings.TrimSpace(string(res.Stderr))
	low := strings.ToLower(text)
	// gh suggests gh auth login after a 401 too, so a 401 is checked first.
	switch {
	case strings.Contains(low, "http 401") || strings.Contains(low, "bad credentials"):
		return &Error{Kind: BadCredentials, Message: "gh's login is no longer valid", Fix: "run gh auth login again", Detail: text}
	case res.ExitCode == exitAuth || strings.Contains(low, "gh auth login") || strings.Contains(low, "not logged in"):
		return &Error{Kind: NotLoggedIn, Message: "gh is not logged in", Fix: "run gh auth login", Detail: text}
	case strings.Contains(low, "rate limit"):
		return rateLimitError(text)
	case strings.Contains(low, "insufficient_scopes") || strings.Contains(low, "required scopes") ||
		strings.Contains(low, "read:project"):
		return scopeError(text)
	case strings.Contains(low, "has disabled issues"):
		// gh issue list and gh issue view print "the 'owner/name'
		// repository has disabled issues" and exit 1.
		return &Error{Kind: IssuesDisabled, Message: "the repository has GitHub Issues turned off", Detail: text}
	case strings.Contains(low, "could not resolve to") || strings.Contains(low, "http 404"):
		return &Error{Kind: NotFound, Message: "not found on GitHub", Detail: text}
	}
	for _, h := range networkHints {
		if strings.Contains(low, h) {
			return &Error{Kind: Network, Message: "gh could not reach GitHub",
				Fix: "check your internet connection; Focus tries again later", Detail: text}
		}
	}
	if text == "" {
		text = fmt.Sprintf("exit status %d", res.ExitCode)
	}
	return &Error{Kind: Other, Message: "gh failed", Detail: text}
}
