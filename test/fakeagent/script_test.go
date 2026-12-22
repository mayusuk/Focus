package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseScript(t *testing.T) {
	src := `# a comment
prompt

tool Bash
ask Which database should I use?
permission Write
limit rate_limit
crash 3
exit
commit
push
done
sleep 250
wait
`
	got, err := parseScript("s.txt", strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	want := []step{
		{Line: 2, Op: "prompt"},
		{Line: 4, Op: "tool", Arg: "Bash"},
		{Line: 5, Op: "ask", Arg: "Which database should I use?"},
		{Line: 6, Op: "permission", Arg: "Write"},
		{Line: 7, Op: "limit", Arg: "rate_limit"},
		{Line: 8, Op: "crash", Arg: "3", N: 3},
		{Line: 9, Op: "exit"},
		{Line: 10, Op: "commit"},
		{Line: 11, Op: "push"},
		{Line: 12, Op: "done"},
		{Line: 13, Op: "sleep", Arg: "250", N: 250},
		{Line: 14, Op: "wait"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseScript:\n got %+v\nwant %+v", got, want)
	}
}

func TestParseScriptMalformed(t *testing.T) {
	for _, tc := range []struct {
		name, src, want string
	}{
		{"unknown step", "prompt\nfly away\n", `s.txt:2: unknown step "fly"`},
		{"tool without a name", "\n\ntool\n", "s.txt:3: tool takes one word"},
		{"tool with two words", "tool Bash Write", "s.txt:1: tool takes one word"},
		{"ask without text", "# c\nask   \n", "s.txt:2: ask needs text"},
		{"permission without a tool", "permission", "s.txt:1: permission takes one word"},
		{"unknown limit", "prompt\nlimit tired", `s.txt:2: unknown limit kind "tired"`},
		{"crash without a code", "crash", "s.txt:1: crash takes a whole number"},
		{"crash with zero", "crash 0", "s.txt:1: crash takes an exit code from 1 to 255"},
		{"crash past 255", "crash 256", "s.txt:1: crash takes an exit code from 1 to 255"},
		{"sleep with a word", "sleep soon", "s.txt:1: sleep takes a whole number"},
		{"negative sleep", "sleep -5", "s.txt:1: sleep takes milliseconds of 0 or more"},
		{"exit with an argument", "exit 0", "s.txt:1: exit takes nothing after it"},
		{"prompt with text", "prompt hello", "s.txt:1: prompt takes nothing after it"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseScript("s.txt", strings.NewReader(tc.src))
			if err == nil || !strings.HasPrefix(err.Error(), tc.want) {
				t.Errorf("parseScript(%q) = %v, want an error starting %q", tc.src, err, tc.want)
			}
		})
	}
}

func TestParseArgs(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want options
	}{
		{"launch", []string{"--session-id", "s1", "--model", "opus", "--", "Fix it"},
			options{SessionID: "s1", Model: "opus", Prompt: "Fix it", HasPrompt: true}},
		{"launch without a model", []string{"--session-id", "s1", "--", "-starts with a dash"},
			options{SessionID: "s1", Prompt: "-starts with a dash", HasPrompt: true}},
		{"prompt without --", []string{"--session-id", "s1", "Fix it"},
			options{SessionID: "s1", Prompt: "Fix it", HasPrompt: true}},
		{"resume", []string{"--resume", "s1", "--model", "sonnet"},
			options{SessionID: "s1", Model: "sonnet", Resume: true}},
		{"resume with a prompt", []string{"--resume", "s1", "--model", "sonnet", "--", "- go\non"},
			options{SessionID: "s1", Model: "sonnet", Resume: true, Prompt: "- go\non", HasPrompt: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseArgs(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("parseArgs(%q) = %+v, want %+v", tc.args, got, tc.want)
			}
		})
	}

	o, err := parseArgs([]string{"--", "hi"})
	if err != nil || len(o.SessionID) != 36 {
		t.Errorf("without --session-id: %+v, %v; want a generated UUID", o, err)
	}
	for _, bad := range [][]string{
		{"--session-id"},
		{"--verbose"},
		{"--session-id", "s1", "--", "one", "two"},
	} {
		if _, err := parseArgs(bad); err == nil {
			t.Errorf("parseArgs(%q) succeeded, want an error", bad)
		}
	}
}
