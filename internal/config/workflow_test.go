package config

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var sampleTicket = Ticket{
	Repo:   "acme/api",
	Number: 42,
	Title:  "Retry failed webhooks",
	Body:   "Webhooks that fail are dropped.\n\nRetry them three times.\n",
	Comments: []Comment{
		{Author: "alice", Body: "Use exponential backoff."},
		{Author: "", Body: "From an import, with no author."},
		{Author: "bob", Body: "   "}, // empty: left out
	},
}

func TestWorkflowFrontMatter(t *testing.T) {
	tests := []struct {
		name string
		text string
		want Workflow
	}{
		{"no front matter", "Work on {{ticket.title}}\n",
			Workflow{Finish: FinishPR, AutoStart: false, MaxSessions: 1, Template: "Work on {{ticket.title}}\n"}},
		{"empty front matter", "---\n---\nWork on {{ticket.title}}\n",
			Workflow{Finish: FinishPR, AutoStart: false, MaxSessions: 1, Template: "Work on {{ticket.title}}\n"}},
		{"finish only", "---\nfinish = \"push\"\n---\nGo.\n",
			Workflow{Finish: FinishPush, MaxSessions: 1, Template: "Go.\n"}},
		{"every key", "---\nfinish = \"done\" # comment\nauto_start = true\nmax_sessions = 3\n---\nGo, then run focus done.\n",
			Workflow{Finish: FinishDone, AutoStart: true, MaxSessions: 3, Template: "Go, then run focus done.\n"}},
		{"CRLF line ends", "---\r\nfinish = \"push\"\r\n---\r\nGo.\r\n",
			Workflow{Finish: FinishPush, MaxSessions: 1, Template: "Go.\n"}},
		{"byte order mark", "\ufeff---\nmax_sessions = 2\n---\nGo.\n",
			Workflow{Finish: FinishPR, MaxSessions: 2, Template: "Go.\n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf, warnings, problems := parseWorkflow("w.md", "w", tt.text)
			if len(problems) > 0 || len(warnings) > 0 {
				t.Fatalf("problems %v, warnings %v", problems, warnings)
			}
			tt.want.Name, tt.want.File = "w", "w.md"
			if *wf != tt.want {
				t.Errorf("got %+v, want %+v", *wf, tt.want)
			}
		})
	}
}

func TestWorkflowProblems(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []string
	}{
		{"bad finish", "---\nfinish = \"merge\"\n---\nGo.\n", []string{`finish = "merge" is not a finish signal`}},
		{"empty finish", "---\nfinish = \"\"\n---\nGo.\n", []string{`finish = "" is not a finish signal`}},
		{"max_sessions 0", "---\nmax_sessions = 0\n---\nGo.\n", []string{"max_sessions = 0 is less than 1"}},
		{"unknown front-matter key", "---\nfinsh = \"pr\"\n---\nGo.\n", []string{`unknown front-matter key "finsh"`}},
		{"unclosed front matter", "---\nfinish = \"pr\"\nGo.\n", []string{"no closing --- line"}},
		{"invalid TOML", "---\nfinish = pr\n---\nGo.\n", []string{"not valid TOML: line 2"}},
		{"unknown field", "---\n---\nWork on {{ticket.titel}} for {{ticket.author}}, {{ ticket.titel }}\n",
			[]string{"unknown field {{ticket.author}}", "unknown field {{ticket.titel}}"}},
		{"collected", "---\nfinish = \"x\"\nmax_sessions = -1\n---\n{{nope}}\n",
			[]string{`finish = "x"`, "max_sessions = -1", "unknown field {{nope}}"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf, _, problems := parseWorkflow("/d/workflows/w.md", "w", tt.text)
			if wf != nil {
				t.Errorf("got a workflow despite problems")
			}
			if len(problems) != len(tt.want) {
				t.Fatalf("problems = %v, want %d", problems, len(tt.want))
			}
			for i, w := range tt.want {
				if !strings.Contains(problems[i].Message, w) {
					t.Errorf("problem %d = %q, want it to say %q", i, problems[i].Message, w)
				}
				if problems[i].File != "/d/workflows/w.md" || problems[i].Fix == "" {
					t.Errorf("problem %d = %+v, want the file and a fix", i, problems[i])
				}
			}
		})
	}
}

func TestLoadWorkflowMissingFile(t *testing.T) {
	_, _, problems := LoadWorkflow(filepath.Join(t.TempDir(), "absent.md"), "absent")
	if len(problems) != 1 {
		t.Fatalf("problems = %v, want one", problems)
	}
}

func TestRenderEveryField(t *testing.T) {
	wf := mustParse(t, "{{ticket.repo}} {{ticket.number}} {{ ticket.title }}\n\n{{ticket.body}}\n\n{{ticket.comments}}\n\nNote: {{note}}\n")
	got := wf.Render(sampleTicket, "  Keep the API stable.\n")
	want := `acme/api 42 Retry failed webhooks

Webhooks that fail are dropped.

Retry them three times.

Comment from @alice:
Use exponential backoff.

Comment:
From an import, with no author.

Note: Keep the API stable.
`
	if got != want {
		t.Errorf("Render =\n%s\nwant\n%s", got, want)
	}
}

func TestRenderEmptyFieldsDropTheirLine(t *testing.T) {
	tmpl := "{{note}}\n\nWork on {{ticket.title}}\n\n{{ticket.body}}\n\n{{ticket.comments}}\n\n{{note}}\n\nThen stop.\n\n{{note}}\n"
	wf := mustParse(t, tmpl)
	tests := []struct {
		name   string
		ticket Ticket
		note   string
		want   string
	}{
		{"empty note", sampleTicket, "",
			"Work on Retry failed webhooks\n\nWebhooks that fail are dropped.\n\nRetry them three times.\n\n" +
				"Comment from @alice:\nUse exponential backoff.\n\nComment:\nFrom an import, with no author.\n\nThen stop.\n"},
		{"blank note", sampleTicket, " \n\t", ""},
		{"no body, comments or note", Ticket{Repo: "a/b", Number: 1, Title: "T"}, "",
			"Work on T\n\nThen stop.\n"},
		{"a note", Ticket{Title: "T"}, "Hurry.",
			"Hurry.\n\nWork on T\n\nHurry.\n\nThen stop.\n\nHurry.\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := wf.Render(tt.ticket, tt.note)
			if tt.want != "" && got != tt.want {
				t.Errorf("Render =\n%q\nwant\n%q", got, tt.want)
			}
			if strings.Contains(got, "\n\n\n") {
				t.Errorf("Render left an empty paragraph:\n%q", got)
			}
		})
	}
}

func TestRenderKeepsInlineEmptyFieldAndOwnBlankLines(t *testing.T) {
	wf := mustParse(t, "Title: {{ticket.title}}\nNote: {{note}}\n\n\nEnd.\n")
	if got, want := wf.Render(Ticket{Title: "T"}, ""), "Title: T\nNote: \n\n\nEnd.\n"; got != want {
		t.Errorf("Render = %q, want %q", got, want)
	}
}

func TestRenderDoesNotExpandValues(t *testing.T) {
	wf := mustParse(t, "{{ticket.body}}\n\n{{note}}\n")
	got := wf.Render(Ticket{Body: "Mention {{note}} and {{ticket.title}} literally."}, "")
	if want := "Mention {{note}} and {{ticket.title}} literally.\n"; got != want {
		t.Errorf("Render = %q, want %q", got, want)
	}
}

func TestDefaultWorkflow(t *testing.T) {
	wf := DefaultWorkflow()
	if wf.Name != DefaultWorkflowName || wf.File != "" || wf.Finish != FinishPR || wf.AutoStart || wf.MaxSessions != 1 {
		t.Errorf("DefaultWorkflow = %+v", wf)
	}
	if unknown := unknownFields(wf.Template); len(unknown) != 0 {
		t.Errorf("built-in template names unknown fields %v", unknown)
	}

	// The built-in text is plan.md's ship-feature example, after its front
	// matter and the comment that names the file.
	example, _, problems := LoadWorkflow(filepath.Join("testdata", "plan-example", "workflows", "ship-feature.md"), "ship-feature")
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	_, exampleText, _ := strings.Cut(example.Template, "-->\n")
	if exampleText != wf.Template {
		t.Errorf("built-in template differs from plan.md's example:\n%q\n%q", wf.Template, exampleText)
	}

	got := wf.Render(sampleTicket, "")
	want := `Work on acme/api#42: Retry failed webhooks

Webhooks that fail are dropped.

Retry them three times.

Comment from @alice:
Use exponential backoff.

Comment:
From an import, with no author.

When done, commit, push the branch and open a draft PR whose body says "Fixes #42".
`
	if got != want {
		t.Errorf("Render =\n%s\nwant\n%s", got, want)
	}
	withNote := wf.Render(sampleTicket, "Mind the tests.")
	if !strings.Contains(withNote, "From an import, with no author.\n\nMind the tests.\n\nWhen done") {
		t.Errorf("note not in its paragraph:\n%s", withNote)
	}
}

func TestUnknownFieldsSorted(t *testing.T) {
	got := unknownFields("{{b}} {{a}} {{ticket.repo}} {{b}}")
	if want := []string{"a", "b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("unknownFields = %v, want %v", got, want)
	}
}

func mustParse(t *testing.T, tmpl string) *Workflow {
	t.Helper()
	wf, _, problems := parseWorkflow("w.md", "w", tmpl)
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	return wf
}
