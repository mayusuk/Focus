package packaging

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// releaseRepo is a repository of one commit, the folder of the fake gh
// (testdata/gh), and the folder publish.sh leaves its files in.
type releaseRepo struct {
	t              *testing.T
	repo, gh, dist string
	env            []string
}

func newReleaseRepo(t *testing.T) *releaseRepo {
	t.Helper()
	r := &releaseRepo{t: t, repo: t.TempDir(), gh: t.TempDir()}
	bin, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	r.env = append(gitEnv(), "GH_FAKE="+r.gh, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	git(t, r.repo, "init", "--quiet")
	r.commit("one")
	return r
}

// gitEnv keeps the developer's own git settings, such as signing, out.
func gitEnv() []string {
	return []string{"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com"}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), gitEnv()...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *releaseRepo) commit(content string) {
	r.t.Helper()
	writeFile(r.t, filepath.Join(r.repo, "file"), content)
	git(r.t, r.repo, "add", "file")
	git(r.t, r.repo, "commit", "--quiet", "-m", content)
}

// publish runs publish.sh into a new folder, as each run of the job has.
func (r *releaseRepo) publish(tag string) (string, error) {
	r.t.Helper()
	r.dist = filepath.Join(r.t.TempDir(), "dist")
	stdout, stderr, err := script(r.t, r.repo, r.env, "release/publish.sh", tag, r.dist)
	return stdout + stderr, err
}

func (r *releaseRepo) mustPublish(tag string) {
	r.t.Helper()
	if out, err := r.publish(tag); err != nil {
		r.t.Fatalf("publish %s: %v\n%s", tag, err, out)
	}
}

func (r *releaseRepo) asset(name string) string {
	r.t.Helper()
	return readFile(r.t, filepath.Join(r.gh, "release", "assets", name))
}

func (r *releaseRepo) isDraft() bool {
	_, err := os.Stat(filepath.Join(r.gh, "release", "draft"))
	return err == nil
}

func (r *releaseRepo) log() string {
	b, _ := os.ReadFile(filepath.Join(r.gh, "log"))
	return string(b)
}

// checkReleased checks that the release is published with its archive and the
// checksum of that archive, and that dist has the same two.
func (r *releaseRepo) checkReleased(version string) {
	r.t.Helper()
	archive := "focus-" + version + ".tar.gz"
	sum := sha256.Sum256([]byte(r.asset(archive)))
	if got, want := r.asset(archive+".sha256"), hex.EncodeToString(sum[:])+"  "+archive+"\n"; got != want {
		r.t.Errorf("checksum = %q, want %q", got, want)
	}
	for _, name := range []string{archive, archive + ".sha256"} {
		if readFile(r.t, filepath.Join(r.dist, name)) != r.asset(name) {
			r.t.Errorf("dist's %s is not the released one", name)
		}
	}
	if r.isDraft() {
		r.t.Error("the release is still a draft")
	}
}

func TestPublish(t *testing.T) {
	r := newReleaseRepo(t)
	r.mustPublish("v1.2.3")
	r.checkReleased("1.2.3")
	if !strings.Contains(r.log(), "release create v1.2.3 --verify-tag --draft --title v1.2.3 --generate-notes\n") {
		t.Errorf("gh ran:\n%s", r.log())
	}
	out, err := exec.Command("tar", "-tzf", filepath.Join(r.dist, "focus-1.2.3.tar.gz")).Output()
	if err != nil || !strings.Contains(string(out), "focus-1.2.3/file\n") {
		t.Errorf("the archive holds %q, %v", out, err)
	}
}

func TestPublishPreRelease(t *testing.T) {
	r := newReleaseRepo(t)
	r.mustPublish("v1.2.3-rc.1")
	r.checkReleased("1.2.3-rc.1")
	if !strings.Contains(r.log(), "--generate-notes --prerelease\n") {
		t.Errorf("gh ran:\n%s", r.log())
	}
}

func TestPublishBadTag(t *testing.T) {
	r := newReleaseRepo(t)
	if out, err := r.publish("v1.2"); err == nil || !strings.Contains(out, "is not a release tag") || r.log() != "" {
		t.Errorf("%v, %s\ngh ran:\n%s", err, out, r.log())
	}
}

// A run that fails at any step leaves no published release, and the next run
// finishes it.
func TestPublishAgainAfterAFailure(t *testing.T) {
	for _, step := range []string{"view", "create", "upload", "edit"} {
		t.Run(step, func(t *testing.T) {
			r := newReleaseRepo(t)
			fail := filepath.Join(r.gh, "fail")
			writeFile(t, fail, step)
			if out, err := r.publish("v1.2.3"); err == nil || !strings.Contains(out, "HTTP 502") {
				t.Fatalf("%v, %s", err, out)
			}
			if _, err := os.Stat(filepath.Join(r.gh, "release")); err == nil && !r.isDraft() {
				t.Error("a release that isn't finished is published")
			}
			if err := os.Remove(fail); err != nil {
				t.Fatal(err)
			}
			r.mustPublish("v1.2.3")
			r.checkReleased("1.2.3")
		})
	}
}

func TestPublishAgainKeepsTheArchive(t *testing.T) {
	r := newReleaseRepo(t)
	r.mustPublish("v1.2.3")
	// The same files packed differently, as another version of gzip would.
	const repack = `cd "$1"; gunzip -c "$2" | gzip -1 -n >new; mv new "$2"; shasum -a 256 "$2" >"$2.sha256"`
	assets := filepath.Join(r.gh, "release", "assets")
	if out, err := exec.Command("bash", "-ec", repack, "-", assets, "focus-1.2.3.tar.gz").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	released := r.asset("focus-1.2.3.tar.gz")

	r.mustPublish("v1.2.3")
	r.checkReleased("1.2.3")
	if r.asset("focus-1.2.3.tar.gz") != released {
		t.Error("the second run replaced the archive")
	}
	if n := strings.Count(r.log(), "release upload"); n != 2 {
		t.Errorf("%d uploads in two runs, want 2:\n%s", n, r.log())
	}
}

func TestPublishAgainAfterACutOffUpload(t *testing.T) {
	r := newReleaseRepo(t)
	for _, dir := range []string{"assets", "partial"} {
		if err := os.MkdirAll(filepath.Join(r.gh, "release", dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(r.gh, "release", "draft"), "")
	writeFile(t, filepath.Join(r.gh, "release", "partial", "focus-1.2.3.tar.gz"), "half")
	r.mustPublish("v1.2.3")
	r.checkReleased("1.2.3")
}

func TestPublishFailedDownload(t *testing.T) {
	r := newReleaseRepo(t)
	r.mustPublish("v1.2.3")
	writeFile(t, filepath.Join(r.gh, "fail"), "download")
	if out, err := r.publish("v1.2.3"); err == nil || !strings.Contains(out, "HTTP 502") {
		t.Errorf("%v, %s", err, out)
	}
}

func TestPublishRefusesATagThatMoved(t *testing.T) {
	r := newReleaseRepo(t)
	r.mustPublish("v1.2.3")
	released := r.asset("focus-1.2.3.tar.gz")
	r.commit("two")
	if out, err := r.publish("v1.2.3"); err == nil || !strings.Contains(out, "release this commit under a new version") {
		t.Errorf("%v, %s", err, out)
	}
	if r.asset("focus-1.2.3.tar.gz") != released {
		t.Error("the archive was replaced")
	}
}

func TestPublishRefusesAChecksumThatDoesNotMatch(t *testing.T) {
	r := newReleaseRepo(t)
	r.mustPublish("v1.2.3")
	writeFile(t, filepath.Join(r.gh, "release", "assets", "focus-1.2.3.tar.gz.sha256"), "other")
	if out, err := r.publish("v1.2.3"); err == nil || !strings.Contains(out, "doesn't match") {
		t.Errorf("%v, %s", err, out)
	}
}

const testToken = "tap-token-that-must-not-show"

// pushFormula runs push-formula.sh against the tap at url, and fails the test
// if the token shows.
func pushFormula(t *testing.T, url, formula, version string) (string, error) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "focus.rb")
	writeFile(t, file, formula)
	env := append(gitEnv(), "HOMEBREW_TAP_TOKEN="+testToken, "TAP_URL="+url)
	stdout, stderr, err := script(t, t.TempDir(), env, "release/push-formula.sh", file, version)
	if strings.Contains(stdout+stderr, testToken) {
		t.Errorf("the output shows the token:\n%s%s", stdout, stderr)
	}
	return stdout + stderr, err
}

// newTap is a bare repository with one commit that holds files.
func newTap(t *testing.T, files map[string]string) string {
	t.Helper()
	work, tap := t.TempDir(), filepath.Join(t.TempDir(), "tap.git")
	git(t, work, "init", "--quiet")
	for name, content := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(work, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(work, name), content)
	}
	git(t, work, "add", ".")
	git(t, work, "commit", "--quiet", "-m", "tap")
	git(t, work, "clone", "--quiet", "--bare", work, tap)
	return tap
}

func TestPushFormula(t *testing.T) {
	tap := newTap(t, map[string]string{"README.md": "tap", "Formula/other.rb": "class Other < Formula\n"})
	for _, version := range []string{"1.2.3", "1.2.4-rc.1"} {
		if out, err := pushFormula(t, tap, "formula "+version, version); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if got := git(t, tap, "show", "HEAD:Formula/focus.rb"); got != "formula "+version {
			t.Errorf("the tap has %q", got)
		}
		if got := git(t, tap, "log", "-1", "--format=%s"); got != "focus "+version {
			t.Errorf("the commit says %q", got)
		}
	}
	head := git(t, tap, "rev-parse", "HEAD")
	if out, err := pushFormula(t, tap, "formula 1.2.4-rc.1", "1.2.4-rc.1"); err != nil || !strings.Contains(out, "already has this formula") {
		t.Errorf("%v, %s", err, out)
	}
	if git(t, tap, "rev-parse", "HEAD") != head {
		t.Error("pushing the same formula again made a commit")
	}
}

func TestPushFormulaToAnEmptyTap(t *testing.T) {
	tap := filepath.Join(t.TempDir(), "tap.git")
	git(t, ".", "init", "--quiet", "--bare", tap)
	if out, err := pushFormula(t, tap, "formula", "1.2.3"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := git(t, tap, "show", "HEAD:Formula/focus.rb"); got != "formula" {
		t.Errorf("the tap has %q", got)
	}
}

// A Formula folder would hide the formulae a tap has at its root.
func TestPushFormulaRefusesATapWithFormulaeAtItsRoot(t *testing.T) {
	tap := newTap(t, map[string]string{"other.rb": "class Other < Formula\nend\n"})
	head := git(t, tap, "rev-parse", "HEAD")
	if out, err := pushFormula(t, tap, "formula", "1.2.3"); err == nil || !strings.Contains(out, "Move them to Formula/") {
		t.Errorf("%v, %s", err, out)
	}
	if git(t, tap, "rev-parse", "HEAD") != head {
		t.Error("the tap changed")
	}
}

func TestPushFormulaFails(t *testing.T) {
	if out, err := pushFormula(t, filepath.Join(t.TempDir(), "none"), "formula", "1.2.3"); err == nil {
		t.Errorf("a tap that isn't there: %s", out)
	}
	_, stderr, err := script(t, ".", []string{"HOMEBREW_TAP_TOKEN="}, "release/push-formula.sh", "focus.rb", "1.2.3")
	if err == nil || !strings.Contains(stderr, "HOMEBREW_TAP_TOKEN") {
		t.Errorf("no token: %v, %s", err, stderr)
	}
}

// git gets the token from the helper that push-formula.sh configures.
func TestPushFormulaCredentialHelper(t *testing.T) {
	var helper string
	for _, line := range strings.Split(readFile(t, "release/push-formula.sh"), "\n") {
		if _, rest, ok := strings.Cut(line, "'credential.helper="); ok {
			helper = strings.TrimSuffix(rest, "')")
		}
	}
	cmd := exec.Command("git", "-c", "credential.helper=", "-c", "credential.helper="+helper, "credential", "fill")
	cmd.Env = append(os.Environ(), append(gitEnv(), "HOMEBREW_TAP_TOKEN="+testToken, "GIT_TERMINAL_PROMPT=0")...)
	cmd.Stdin = strings.NewReader("protocol=https\nhost=github.com\n\n")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "username=x-access-token\npassword="+testToken+"\n") {
		t.Errorf("git credential fill: %v\n%s", err, out)
	}
}
