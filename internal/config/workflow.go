package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// Finish is the signal that a session has done its work (plan.md, Finish
// signals): an open PR, a pushed branch, or `focus done`.
type Finish string

const (
	FinishPR   Finish = "pr"
	FinishPush Finish = "push"
	FinishDone Finish = "done"
)

// DefaultWorkflowName names the built-in workflow a project without a
// `workflow` key uses.
const DefaultWorkflowName = "default"

// defaultTemplate is plan.md's ship-feature example, with {{ticket.closing}}
// for its "Fixes #{{ticket.number}}", which names another issue when the
// session works in a repo that isn't the ticket's (#132).
const defaultTemplate = `Work on {{ticket.repo}}#{{ticket.number}}: {{ticket.title}}

{{ticket.body}}

{{ticket.comments}}

{{note}}

When done, commit, push the branch and open a draft PR whose body says "{{ticket.closing}}".
`

// Workflow is a workflows/<name>.md file: its front matter and the template
// of the first prompt Focus gives the agent (FR-009, FR-023, FR-035).
type Workflow struct {
	Name        string
	File        string // empty for the built-in default
	Finish      Finish
	AutoStart   bool
	MaxSessions int
	Template    string
}

// Ticket is what a workflow template can name. The tracker fills in all but
// WorkRepo and KeepOpen, which are the dispatch's.
type Ticket struct {
	Repo     string // owner/name
	Number   int
	Title    string
	Body     string
	Comments []Comment
	// WorkRepo is the owner/name of the repo the session works in, where its
	// pull request will be. Empty means the ticket's own.
	WorkRepo string
	// KeepOpen says the session's pull request must not close the ticket when
	// it merges, since sessions in other repos work on the ticket too.
	KeepOpen bool
}

// FullRef names the ticket from any repo: acme/web#7.
func (t Ticket) FullRef() string { return t.Repo + "#" + strconv.Itoa(t.Number) }

// Ref names the ticket from the repo the session works in: #7 in the
// ticket's own repo, and acme/web#7 in any other. GitHub's repo names compare
// without case.
func (t Ticket) Ref() string {
	if t.WorkRepo == "" || strings.EqualFold(t.WorkRepo, t.Repo) {
		return "#" + strconv.Itoa(t.Number)
	}
	return t.FullRef()
}

// Closing is the line the body of the session's pull request should have:
// "Fixes" and the ticket, which closes it on merge, or "Part of" and the
// ticket when the pull request must leave it open.
func (t Ticket) Closing() string {
	if t.KeepOpen {
		return "Part of " + t.Ref()
	}
	return "Fixes " + t.Ref()
}

// Comment is one comment on a ticket.
type Comment struct {
	Author string
	Body   string
}

// The fields a template may name.
const (
	fieldRepo     = "ticket.repo"
	fieldNumber   = "ticket.number"
	fieldTitle    = "ticket.title"
	fieldBody     = "ticket.body"
	fieldComments = "ticket.comments"
	fieldRef      = "ticket.ref"
	fieldClosing  = "ticket.closing"
	fieldNote     = "note"
)

var knownFields = map[string]bool{
	fieldRepo: true, fieldNumber: true, fieldTitle: true,
	fieldBody: true, fieldComments: true, fieldNote: true,
	fieldRef: true, fieldClosing: true,
}

var fieldRE = regexp.MustCompile(`\{\{\s*([^{}]*?)\s*\}\}`)

// closingNumberRE finds one of GitHub's closing words before the ticket's bare
// number, such as "Fixes #{{ticket.number}}". GitHub takes the words in any
// case, with or without a colon.
var closingNumberRE = regexp.MustCompile(`(?i)\b(?:close[sd]?|fix(?:es|ed)?|resolve[sd]?):?\s+#\{\{\s*ticket\.number\s*\}\}`)

// closingNumberWarning warns about a template that closes the ticket by its
// bare number, for a project with several repos: in a repo that isn't the
// ticket's the number names another issue, and with sessions in several repos
// the first pull request to merge would close the ticket.
func (w *Workflow) closingNumberWarning() (Problem, bool) {
	found := closingNumberRE.FindString(w.Template)
	if found == "" {
		return Problem{}, false
	}
	return Problem{
		File: w.File,
		Message: fmt.Sprintf("the project has several repos, but the prompt says %q, which names the wrong issue from a repo that isn't the ticket's",
			strings.Join(strings.Fields(found), " ")),
		Fix: "write {{ticket.closing}} instead, which names the ticket from any repo",
	}, true
}

// DefaultWorkflow returns the built-in workflow: plan.md's ship-feature
// example, which opens a PR.
func DefaultWorkflow() *Workflow {
	return &Workflow{
		Name:        DefaultWorkflowName,
		Finish:      FinishPR,
		MaxSessions: 1,
		Template:    defaultTemplate,
	}
}

// frontMatter is the TOML between the --- lines.
type frontMatter struct {
	Finish      string `toml:"finish"`
	AutoStart   bool   `toml:"auto_start"`
	MaxSessions int    `toml:"max_sessions"`
}

// LoadWorkflow reads a workflow file. Every problem in it comes back at once;
// warnings are problems that don't stop the workflow from loading.
func LoadWorkflow(path, name string) (wf *Workflow, warnings, problems []Problem) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, []Problem{{File: path, Message: err.Error()}}
	}
	return parseWorkflow(path, name, string(data))
}

func parseWorkflow(path, name, text string) (*Workflow, []Problem, []Problem) {
	var problems, warnings []Problem
	add := func(msg, fix string) { problems = append(problems, Problem{File: path, Message: msg, Fix: fix}) }

	text = strings.TrimPrefix(strings.ReplaceAll(text, "\r\n", "\n"), "\ufeff")
	fm := frontMatter{Finish: string(FinishPR), MaxSessions: 1}
	body := text
	if first, rest, _ := strings.Cut(text, "\n"); strings.TrimSpace(first) == "---" {
		head, tail, ok := cutFrontMatter(rest)
		if !ok {
			add("the front matter has no closing --- line", "end the front matter with a line that holds only ---")
			return nil, nil, problems
		}
		body = tail
		md, err := toml.Decode(head, &fm)
		if err != nil {
			add("the front matter is not valid TOML: "+tomlError(err, 1), `write it as TOML, such as finish = "pr"`)
			return nil, nil, problems
		}
		for _, k := range md.Undecoded() {
			add(fmt.Sprintf("unknown front-matter key %q", k.String()), "use finish, auto_start or max_sessions")
		}
	}

	wf := &Workflow{
		Name:        name,
		File:        path,
		Finish:      Finish(fm.Finish),
		AutoStart:   fm.AutoStart,
		MaxSessions: fm.MaxSessions,
		Template:    body,
	}
	switch wf.Finish {
	case FinishPR, FinishPush, FinishDone:
	default:
		add(fmt.Sprintf("finish = %q is not a finish signal", fm.Finish), `set finish to "pr", "push" or "done"`)
	}
	if wf.MaxSessions < 1 {
		add(fmt.Sprintf("max_sessions = %d is less than 1", wf.MaxSessions), "set max_sessions to 1 or more, or leave it out for 1")
	}
	for _, f := range unknownFields(body) {
		add(fmt.Sprintf("the template names an unknown field {{%s}}", f),
			"use {{ticket.repo}}, {{ticket.number}}, {{ticket.title}}, {{ticket.body}}, {{ticket.comments}}, {{ticket.ref}}, {{ticket.closing}} or {{note}}")
	}
	if wf.Finish == FinishDone && !strings.Contains(body, "focus done") {
		warnings = append(warnings, Problem{
			File:    path,
			Message: `finish = "done", but the prompt never tells the agent to run focus done`,
			Fix:     "end the prompt with \"When finished, run `focus done`.\"",
		})
	}
	if len(problems) > 0 {
		return nil, warnings, problems
	}
	return wf, warnings, nil
}

// cutFrontMatter splits what follows the opening --- line at the closing one.
func cutFrontMatter(rest string) (head, body string, ok bool) {
	var lines []string
	for {
		line, after, more := strings.Cut(rest, "\n")
		if strings.TrimSpace(line) == "---" {
			return strings.Join(lines, "\n"), after, true
		}
		if !more {
			return "", "", false
		}
		lines = append(lines, line)
		rest = after
	}
}

func unknownFields(tmpl string) []string {
	seen := map[string]bool{}
	for _, m := range fieldRE.FindAllStringSubmatch(tmpl, -1) {
		if !knownFields[m[1]] {
			seen[m[1]] = true
		}
	}
	out := make([]string, 0, len(seen))
	for f := range seen {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

// Render fills the template in with the ticket and the developer's note. A
// line that holds only a field whose value is empty, such as {{note}} with no
// note, is removed together with the blank line that set it apart, so no
// empty paragraph is left behind. Values are inserted as they are: a field
// written inside a ticket's body is not filled in.
func (w *Workflow) Render(t Ticket, note string) string {
	values := map[string]string{
		fieldRepo:     t.Repo,
		fieldNumber:   strconv.Itoa(t.Number),
		fieldTitle:    t.Title,
		fieldBody:     strings.TrimSpace(t.Body),
		fieldComments: formatComments(t.Comments),
		fieldRef:      t.Ref(),
		fieldClosing:  t.Closing(),
		fieldNote:     strings.TrimSpace(note),
	}
	lines := strings.Split(w.Template, "\n")
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if f, ok := soleField(line); ok && values[f] == "" {
			nextBlank := i+1 >= len(lines) || strings.TrimSpace(lines[i+1]) == ""
			if n := len(out); n > 0 && strings.TrimSpace(out[n-1]) == "" && nextBlank {
				out = out[:n-1]
			}
			continue
		}
		out = append(out, fieldRE.ReplaceAllStringFunc(line, func(m string) string {
			return values[fieldRE.FindStringSubmatch(m)[1]]
		}))
	}
	return strings.TrimSpace(strings.Join(out, "\n")) + "\n"
}

// GroupParagraph is what the first prompt of a session in a ticket group says
// after the workflow's text, whichever workflow that is: the session does only
// the part of the ticket in t.WorkRepo, each of the others has a session of
// its own, and the pull request must not close the ticket, which would close
// it for them all.
func GroupParagraph(t Ticket, others []string) string {
	sessions := "has a session of its own, so leave its part to that session"
	if len(others) > 1 {
		sessions = "have sessions of their own, so leave their parts to those sessions"
	}
	workRepo := t.WorkRepo
	if workRepo == "" {
		workRepo = t.Repo
	}
	return fmt.Sprintf("This ticket spans several repositories. This session works in %s: do only that repository's part of the ticket. "+
		"%s %s. "+
		"The body of your pull request must say \"Part of %s\", whatever the text above says, "+
		"and must not use a closing word (such as Fixes, Closes or Resolves) for the ticket, "+
		"since the first pull request to merge would close it for every repository.\n",
		workRepo, joinAnd(others), sessions, t.FullRef())
}

// joinAnd lists names as a sentence does: "a", "a and b", "a, b and c".
func joinAnd(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	last := len(names) - 1
	return strings.Join(names[:last], ", ") + " and " + names[last]
}

// soleField reports the field a line holds when it holds nothing else.
func soleField(line string) (string, bool) {
	s := strings.TrimSpace(line)
	m := fieldRE.FindStringSubmatchIndex(s)
	if m == nil || m[0] != 0 || m[1] != len(s) {
		return "", false
	}
	return s[m[2]:m[3]], true
}

func formatComments(cs []Comment) string {
	var parts []string
	for _, c := range cs {
		body := strings.TrimSpace(c.Body)
		if body == "" {
			continue
		}
		if c.Author != "" {
			parts = append(parts, fmt.Sprintf("Comment from @%s:\n%s", c.Author, body))
		} else {
			parts = append(parts, "Comment:\n"+body)
		}
	}
	return strings.Join(parts, "\n\n")
}

// tomlError shortens a TOML error to one line with its position in the file,
// which starts lineOffset lines before the TOML does.
func tomlError(err error, lineOffset int) string {
	var pe toml.ParseError
	if errors.As(err, &pe) {
		return fmt.Sprintf("line %d: %s", pe.Position.Line+lineOffset, pe.Message)
	}
	return err.Error()
}
