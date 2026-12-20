package config

import (
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// TestExampleLoadsEmpty: the file Focus first writes loads, with no
// projects and nothing wrong.
func TestExampleLoadsEmpty(t *testing.T) {
	dir := dataDir(t, Example, nil)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load(Example) = %v", err)
	}
	if len(cfg.Projects) != 0 || len(cfg.Warnings) != 0 {
		t.Errorf("Load(Example) = %d projects, warnings %v; want none", len(cfg.Projects), cfg.Warnings)
	}
}

// TestExampleUncommented: removing the # from the example's lines gives
// keys Focus knows, and one project; ExampleProject is that same block.
func TestExampleUncommented(t *testing.T) {
	var lines []string
	for i, l := range strings.Split(Example, "\n") {
		if i < 4 { // the explanation at the top stays a comment
			continue
		}
		lines = append(lines, strings.TrimPrefix(strings.TrimPrefix(l, "#"), " "))
	}
	var raw rawConfig
	md, err := toml.Decode(strings.Join(lines, "\n"), &raw)
	if err != nil {
		t.Fatalf("the uncommented example isn't TOML: %v", err)
	}
	if u := md.Undecoded(); len(u) > 0 {
		t.Errorf("the uncommented example has unknown keys %v", u)
	}
	if len(raw.Project) != 1 || raw.Project[0].Name != "my-app" {
		t.Errorf("the uncommented example has projects %+v, want my-app", raw.Project)
	}

	var short rawConfig
	md, err = toml.Decode(ExampleProject, &short)
	if err != nil || len(md.Undecoded()) > 0 {
		t.Fatalf("ExampleProject: %v, unknown keys %v", err, md.Undecoded())
	}
	if len(short.Project) != 1 || short.Project[0].Repos[0].Path != raw.Project[0].Repos[0].Path {
		t.Errorf("ExampleProject = %+v, want the example's project", short.Project)
	}
}
