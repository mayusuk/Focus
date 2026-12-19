package config

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// OwnerKind says whether a board's owner is an organisation or a user. A
// board given as owner/number leaves it unknown, and the tracker looks it up.
type OwnerKind int

const (
	OwnerUnknown OwnerKind = iota
	OwnerOrg
	OwnerUser
)

func (k OwnerKind) String() string {
	switch k {
	case OwnerOrg:
		return "organization"
	case OwnerUser:
		return "user"
	}
	return "unknown"
}

// Board names a GitHub Projects board, whose manual order sets the backlog's.
type Board struct {
	Owner     string
	Number    int
	OwnerKind OwnerKind
}

func (b Board) String() string { return fmt.Sprintf("%s/%d", b.Owner, b.Number) }

// BoardFix says how to write a board.
const BoardFix = "use owner/number, such as acme/7, or the board's URL, such as https://github.com/orgs/acme/projects/7"

// ParseBoard reads a board as config.toml gives it: "owner/number", or the
// board's URL, https://github.com/orgs/<org>/projects/<n> or
// https://github.com/users/<login>/projects/<n>. A URL copied from a view,
// ending in /views/<n>, names the same board.
func ParseBoard(s string) (Board, error) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "://") {
		return parseBoardURL(s)
	}
	owner, num, ok := strings.Cut(s, "/")
	n, err := strconv.Atoi(num)
	if !ok || !validOwner(owner) || err != nil || n <= 0 {
		return Board{}, fmt.Errorf("board %q is not a board", s)
	}
	return Board{Owner: owner, Number: n}, nil
}

func parseBoardURL(s string) (Board, error) {
	bad := fmt.Errorf("board %q is not a GitHub Projects board URL", s)
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") || u.RawQuery != "" || u.Fragment != "" {
		return Board{}, bad
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	// orgs|users, <owner>, projects, <n>, and optionally views, <n>.
	if len(parts) != 4 && !(len(parts) == 6 && parts[4] == "views" && positive(parts[5])) {
		return Board{}, bad
	}
	var kind OwnerKind
	switch parts[0] {
	case "orgs":
		kind = OwnerOrg
	case "users":
		kind = OwnerUser
	default:
		return Board{}, bad
	}
	n, err := strconv.Atoi(parts[3])
	if !validOwner(parts[1]) || parts[2] != "projects" || err != nil || n <= 0 {
		return Board{}, bad
	}
	return Board{Owner: parts[1], Number: n, OwnerKind: kind}, nil
}

func positive(s string) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n > 0
}

// validOwner accepts the characters GitHub allows in a login: letters,
// digits and hyphens.
func validOwner(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

// GitHubRepo is a repository's owner/name on GitHub.
type GitHubRepo struct {
	Owner string
	Name  string
}

func (r GitHubRepo) String() string { return r.Owner + "/" + r.Name }

// ParseRemote reads owner/name from a git remote URL. HTTPS
// (https://github.com/acme/api.git), SSH (ssh://git@github.com/acme/api.git)
// and scp-like SSH (git@github.com:acme/api.git) forms parse. The host is not
// checked, so an SSH host alias such as git@github-work:acme/api.git works.
func ParseRemote(remote string) (GitHubRepo, error) {
	remote = strings.TrimSpace(remote)
	var path string
	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil || u.Host == "" {
			return GitHubRepo{}, fmt.Errorf("remote %q is not a GitHub repository URL", remote)
		}
		path = u.Path
	} else {
		// scp-like: [user@]host:owner/name. A local path has no colon, or a
		// slash before it.
		host, p, ok := strings.Cut(remote, ":")
		if !ok || host == "" || strings.Contains(host, "/") {
			return GitHubRepo{}, fmt.Errorf("remote %q is not a GitHub repository URL", remote)
		}
		path = p
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	owner, name, ok := strings.Cut(path, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return GitHubRepo{}, fmt.Errorf("remote %q is not a GitHub repository URL: want owner/name after the host", remote)
	}
	return GitHubRepo{Owner: owner, Name: name}, nil
}
