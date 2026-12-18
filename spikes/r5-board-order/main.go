// Command r5-board-order is the Phase 0 spike for risk R5 (plan.md): read a
// GitHub Projects (v2) board's open issues, through gh api graphql and the
// developer's gh login, in the order the board shows them, across a
// project's repositories; or, with no board, newest first. See FINDINGS.md.
//
//	r5-board-order board <owner>/<number> [--repo owner/name ...] [-v]
//	r5-board-order board --no-board --repo owner/name [--repo ...] [--limit n]
//
// stdout has one line per issue: position, repo#number, title, and the
// board's Status column in brackets. stderr has the board, its views and how
// each relates to the order printed, what was dropped, and the rate-limit cost.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], execGH, os.Stdout, os.Stderr))
}

const usage = "usage: r5-board-order board <owner>/<number> [--repo owner/name ...] [-v] | board --no-board --repo owner/name [--repo ...] [--limit n]"

type repoList []string

func (r *repoList) String() string { return strings.Join(*r, ",") }
func (r *repoList) Set(s string) error {
	if o, n, ok := strings.Cut(s, "/"); !ok || o == "" || n == "" || strings.Contains(n, "/") {
		return fmt.Errorf("repo %q: want owner/name", s)
	}
	*r = append(*r, s)
	return nil
}

func run(ctx context.Context, args []string, gh ghRunner, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "board" {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	fs := flag.NewFlagSet("board", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var repos repoList
	fs.Var(&repos, "repo", "keep issues from this repo (repeatable; all repos when none)")
	noBoard := fs.Bool("no-board", false, "list open issues of the --repo repos newest first")
	limit := fs.Int("limit", 200, "with --no-board, the most issues read per repo")
	verbose := fs.Bool("v", false, "also print each issue's author, labels, assignees and creation time")

	// Flags may come before or after the board, as in the issue's
	// `board <owner>/<number> [--repo ...]`.
	var pos []string
	rest := args[1:]
	for {
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		rest = fs.Args()[1:]
	}

	var err error
	switch {
	case *noBoard && len(pos) == 0:
		err = runNewest(ctx, gh, repos, *limit, *verbose, stdout, stderr)
	case !*noBoard && len(pos) == 1:
		var ref BoardRef
		if ref, err = ParseBoardRef(pos[0]); err == nil {
			err = runBoard(ctx, gh, ref, repos, *verbose, stdout, stderr)
		}
	default:
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "r5-board-order:", err)
		return 1
	}
	return 0
}

func runBoard(ctx context.Context, gh ghRunner, ref BoardRef, repos []string, verbose bool, stdout, stderr io.Writer) error {
	b, err := ReadBoard(ctx, gh, ref, repos)
	if err != nil {
		return err
	}
	closed := ""
	if b.Closed {
		closed = " (closed)"
	}
	fmt.Fprintf(stderr, "board %s (%s) %q%s %s\n", ref, b.OwnerKind, b.Title, closed, b.URL)
	for _, v := range b.Views {
		fmt.Fprintln(stderr, "  "+v.Note())
	}
	printIssues(stdout, b.Issues, verbose)
	fmt.Fprintf(stderr, "%d open issues kept%s; %d page(s); rate-limit cost %d, %d of %d left\n",
		len(b.Issues), droppedText(b.Dropped), b.Pages, b.TotalCost, b.LastLimits.Remaining, b.LastLimits.Limit)
	return nil
}

func runNewest(ctx context.Context, gh ghRunner, repos []string, limit int, verbose bool, stdout, stderr io.Writer) error {
	if limit <= 0 {
		return errors.New("--limit must be positive")
	}
	issues, err := ReadNewest(ctx, gh, repos, limit)
	if err != nil {
		return err
	}
	printIssues(stdout, issues, verbose)
	fmt.Fprintf(stderr, "%d open issues from %d repo(s), newest first\n", len(issues), len(uniqueRepos(repos)))
	return nil
}

func printIssues(w io.Writer, issues []Issue, verbose bool) {
	for i, is := range issues {
		line := fmt.Sprintf("%3d  %s  %s", i+1, is.Ref(), is.Title)
		if is.Status != "" {
			line += "  [" + is.Status + "]"
		}
		fmt.Fprintln(w, line)
		if verbose {
			fmt.Fprintf(w, "     by %s, created %s, labels %v, assignees %v\n",
				is.Author, is.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"), is.Labels, is.Assignees)
		}
	}
}

// droppedText lists the dropped counts in a fixed order.
func droppedText(d map[string]int) string {
	var parts []string
	for _, k := range []string{"closed", "pull request", "draft", "other repo", "archived", "no access"} {
		if d[k] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", d[k], k))
		}
	}
	for k, n := range d {
		switch k {
		case "closed", "pull request", "draft", "other repo", "archived", "no access":
		default:
			parts = append(parts, fmt.Sprintf("%d %s", n, k))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " (dropped " + strings.Join(parts, ", ") + ")"
}
