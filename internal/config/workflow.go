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

// defaultTemplate is plan.md's ship-feature example.
const defaultTemplate = `Work on {{ticket.repo}}#{{ticket.number}}: {{ticket.title}}

{{ticket.body}}

{{ticket.comments}}

{{note}}

When done, commit, push the branch and open a draft PR whose body says "Fixes #{{ticket.number}}".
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

// Ticket is what a workflow template can name. The tracker fills it in.
type Ticket struct {
	Repo     string // owner/name
	Number   int
	Title    string
	Body     string
	Comments []Comment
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
	fieldNote     = "note"
)

var knownFields = map[string]bool{
	fieldRepo: true, fieldNumber: true, fieldTitle: true,
	fieldBody: true, fieldComments: true, fieldNote: true,
}

var fieldRE = regexp.MustCompile(`\{\{\s*([^{}]*?)\s*\}\}`)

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
			"use {{ticket.repo}}, {{ticket.number}}, {{ticket.title}}, {{ticket.body}}, {{ticket.comments}} or {{note}}")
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
