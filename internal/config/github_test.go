package config

import "testing"

func TestParseBoard(t *testing.T) {
	tests := []struct {
		in   string
		want Board
	}{
		{"acme/7", Board{Owner: "acme", Number: 7}},
		{" acme-labs/12 ", Board{Owner: "acme-labs", Number: 12}},
		{"https://github.com/orgs/acme/projects/7", Board{Owner: "acme", Number: 7, OwnerKind: OwnerOrg}},
		{"https://github.com/orgs/acme/projects/7/", Board{Owner: "acme", Number: 7, OwnerKind: OwnerOrg}},
		{"https://github.com/users/octo-cat/projects/3", Board{Owner: "octo-cat", Number: 3, OwnerKind: OwnerUser}},
		{"https://github.com/users/octo-cat/projects/3/views/2", Board{Owner: "octo-cat", Number: 3, OwnerKind: OwnerUser}},
		{"https://GitHub.com/orgs/acme/projects/7", Board{Owner: "acme", Number: 7, OwnerKind: OwnerOrg}},
	}
	for _, tt := range tests {
		got, err := ParseBoard(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("ParseBoard(%q) = %+v, %v; want %+v", tt.in, got, err, tt.want)
		}
	}
	if got := (Board{Owner: "acme", Number: 7}).String(); got != "acme/7" {
		t.Errorf("String() = %q", got)
	}
}

func TestParseBoardBad(t *testing.T) {
	for _, in := range []string{
		"",
		"acme",
		"acme/",
		"/7",
		"acme/0",
		"acme/-1",
		"acme/seven",
		"acme/7/8",
		"ac me/7",
		"acme_x/7",
		"http://github.com/orgs/acme/projects/7",
		"https://gitlab.com/orgs/acme/projects/7",
		"https://github.com/acme/projects/7",
		"https://github.com/teams/acme/projects/7",
		"https://github.com/orgs/acme/projects",
		"https://github.com/orgs/acme/projects/x",
		"https://github.com/orgs/acme/projects/0",
		"https://github.com/orgs/acme/issues/7",
		"https://github.com/orgs//projects/7",
		"https://github.com/orgs/acme/projects/7/views",
		"https://github.com/orgs/acme/projects/7/views/x",
		"https://github.com/orgs/acme/projects/7/settings/fields",
		"https://github.com/orgs/acme/projects/7?pane=issue",
	} {
		if b, err := ParseBoard(in); err == nil {
			t.Errorf("ParseBoard(%q) = %+v, want an error", in, b)
		}
	}
}

func TestOwnerKindString(t *testing.T) {
	for k, want := range map[OwnerKind]string{OwnerUnknown: "unknown", OwnerOrg: "organization", OwnerUser: "user"} {
		if got := k.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", k, got, want)
		}
	}
}

func TestParseRemote(t *testing.T) {
	want := GitHubRepo{Owner: "acme", Name: "api"}
	for _, in := range []string{
		"git@github.com:acme/api.git",
		"git@github.com:acme/api",
		"git@github.com:/acme/api.git",
		"github.com:acme/api.git",
		"git@github-work:acme/api.git", // an SSH host alias
		"ssh://git@github.com/acme/api.git",
		"ssh://git@github.com:22/acme/api",
		"https://github.com/acme/api.git",
		"https://github.com/acme/api",
		"https://github.com/acme/api/",
		"https://token@github.com/acme/api.git",
		"git://github.com/acme/api.git",
		"  https://github.com/acme/api.git\n",
	} {
		got, err := ParseRemote(in)
		if err != nil || got != want {
			t.Errorf("ParseRemote(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	if got := want.String(); got != "acme/api" {
		t.Errorf("String() = %q", got)
	}
	if got, err := ParseRemote("https://github.com/acme/api.js.git"); err != nil || got.Name != "api.js" {
		t.Errorf("a name with a dot = %+v, %v", got, err)
	}
}

func TestParseRemoteBad(t *testing.T) {
	for _, in := range []string{
		"",
		"/srv/git/api.git",
		"../api",
		"file:///srv/git/acme/api.git",
		"https://github.com/acme",
		"https://github.com/acme/api/extra",
		"git@github.com:acme",
		"git@github.com:acme/",
		"./dir:acme/api",
	} {
		if r, err := ParseRemote(in); err == nil {
			t.Errorf("ParseRemote(%q) = %+v, want an error", in, r)
		}
	}
}
