package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/diff"
	"github.com/mayusuk/focus/internal/editor"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// The e key of the Diff view (US7, FR-024): the file under the cursor, from
// the session's worktree, in the developer's editor.

// EditWhatText is what e says when no file is selected, as on the Checks
// page.
const EditWhatText = "Select a line, a hunk or a file to edit"

// aheadTimeout bounds asking git, before the editor opens, whether the
// worktree is ahead of the pull request's diff.
const aheadTimeout = 2 * time.Second

// fileEdited says that the editor e opened has exited.
type fileEdited struct {
	// id is the session whose file it was.
	id string
	// note is what to tell the developer about the file they had open;
	// empty for nothing.
	note string
	err  error
}

// editRequest is one press of e: the file, and where it was selected.
type editRequest struct {
	// id is the session whose worktree has the file.
	id  string
	f   *diff.File
	row Row
	// mode is the diff the file was selected in, and number and head the
	// pull request and the commit that diff was fetched for.
	mode   diffMode
	number int
	head   string
	// opening is what the status line says while git is asked.
	opening string
}

// editChecked is what git said, before the editor opens, of whether the
// worktree is ahead of the pull request's diff.
type editChecked struct {
	req   *editRequest
	ahead bool
}

// editFile is e: it opens the selected file from the session's worktree, at
// the selected line, read-only while the session is Working (FR-024). What
// can't be opened is refused with its reason, and starts no editor. From a
// pull request's diff it first asks git whether the worktree is ahead, and
// checked opens the editor once git has answered.
func (v *DiffView) editFile(m *Model) tea.Cmd {
	if v.editing || v.checking != nil {
		// The editor is about to open: one press opens one.
		return nil
	}
	f, row := v.underCursor(m)
	if f == nil {
		m.Inform(EditWhatText)
		return nil
	}
	name := printable(f.Path())
	switch {
	case f.Status == diff.Deleted:
		m.Fail(name + " is deleted, so there is no file to edit")
		return nil
	case f.Binary:
		m.Fail(name + " is a binary file, so there are no lines to edit")
		return nil
	case v.sending != "" && v.sendingID == v.SessionID():
		// The store says Working only once the check's log is read and
		// sent, so the file would open writable just before the agent's turn.
		m.Inform(fmt.Sprintf("Not opened: check %s is being sent to %s", v.sending, agentName(v.session)))
		return nil
	}
	req := &editRequest{id: v.SessionID(), f: f, row: row, mode: v.showing(), number: v.prd.number, head: v.prd.head}
	if req.mode != prMode || v.movedOn(req) {
		return v.launch(m, req, false)
	}
	s, _, ok := v.fileNow(m, f)
	if !ok {
		return nil
	}
	req.opening = "Opening " + filepath.Base(name) + "…"
	m.Inform(req.opening)
	v.checking = req
	// Before the editor opens, so the developer's own edit doesn't count.
	ahead := v.aheadNow(s)
	return func() tea.Msg { return editChecked{req: req, ahead: ahead()} }
}

// checked opens the editor now that git has answered. Focus took keys
// meanwhile: the request is dropped when the developer has left the diff, or
// is typing, since the editor would take the screen from what they do now.
func (v *DiffView) checked(m *Model, msg editChecked) tea.Cmd {
	if text, _ := m.Message(); text == msg.req.opening {
		m.msg = message{}
	}
	if v.checking != msg.req {
		// A diff was opened since: another session's, or this one's again.
		return nil
	}
	v.checking = nil
	if m.Current().ID() != Diff || m.Mode() != Normal || m.overlay != nil {
		return nil
	}
	return v.launch(m, msg.req, msg.ahead)
}

// launch opens the editor on req's file. It reads the session and the file
// as they are now, with no wait left before the editor opens: the session's
// agent may have started a turn since the view last read it, or since e was
// pressed.
func (v *DiffView) launch(m *Model, req *editRequest, ahead bool) tea.Cmd {
	s, file, ok := v.fileNow(m, req.f)
	if !ok {
		return nil
	}
	name := printable(req.f.Path())
	total, err := countLines(file)
	if err != nil {
		m.Fail(fmt.Sprintf("Couldn't read %s: %v", name, err))
		return nil
	}
	// A file whose hunks can't be read opens without a line.
	hunks, _ := v.hunksOf(req.f)
	readOnly := s.State == core.StateName(rules.Working)
	command := ""
	if v.opts.Editor != nil {
		command = v.opts.Editor()
	}
	l, err := editor.New(editor.Resolve(command, nil)).Launch(file, editLine(req.row, hunks, total), readOnly)
	if err != nil {
		m.Fail(fmt.Sprintf("Couldn't make a read-only copy of %s: %v", name, err))
		return nil
	}
	var notes []string
	switch {
	case l.Copy:
		notes = append(notes, filepath.Base(name)+" was a read-only copy, since the session was Working")
	case readOnly:
		notes = append(notes, filepath.Base(name)+" was read-only, since the session was Working")
	}
	switch {
	case req.mode != prMode:
		// A pull request opened meanwhile doesn't replace the diff the
		// developer comes back to; w switches to it.
		v.chose, v.mode = true, worktreeMode
	case v.movedOn(req):
		notes = append(notes, "This diff was out of date, so the line may have moved")
	case ahead:
		notes = append(notes, "The worktree is ahead of the PR, so the line may have moved")
	}
	v.editing = true
	return m.RunEditor(l.Cmd, func(err error) tea.Msg {
		note := strings.Join(notes, ". ")
		if cerr := l.Close(); cerr != nil {
			note += ". Focus couldn't delete it: " + cerr.Error()
		}
		return fileEdited{id: req.id, note: note, err: err}
	})
}

// movedOn reports whether the store now has another pull request, or another
// head, than the diff req's file was selected in.
func (v *DiffView) movedOn(req *editRequest) bool {
	return req.number != v.prNumber() || req.head != v.prHead()
}

// fileNow is the session as the store has it now, and the absolute path of
// f in its worktree. When there is no file to open it says why, and ok is
// false.
func (v *DiffView) fileNow(m *Model, f *diff.File) (s store.Session, file string, ok bool) {
	s, err := v.sessionNow(m)
	if err != nil {
		m.Fail("Couldn't read the session, so nothing was opened: " + err.Error())
		return s, "", false
	}
	if s.WorktreePath == "" {
		m.Fail("This session has no worktree to edit files in")
		return s, "", false
	}
	if file, err = worktreeFile(s.WorktreePath, f.Path()); err != nil {
		m.Fail(printable(f.Path()) + " " + err.Error())
		return s, "", false
	}
	return s, file, true
}

// aheadNow returns a check, to run off the UI goroutine, of whether session
// s's worktree has work the pull request's diff shown doesn't. The view's
// ahead flag is only as new as its last fetch, and the agent may have worked
// since; the flag stands in when git can't say, or not in time.
func (v *DiffView) aheadNow(s store.Session) func() bool {
	src, head, last := v.opts.Workspaces, v.prd.head, v.Ahead()
	return func() bool {
		if src == nil || head == "" {
			return last
		}
		// git can't be cancelled: a check that takes too long is left to
		// finish on its own.
		done := make(chan bool, 1)
		go func() {
			ahead, err := src.Ahead(core.WorktreeOf(s), head)
			if err != nil {
				ahead = last
			}
			done <- ahead
		}()
		select {
		case ahead := <-done:
			return ahead
		case <-time.After(aheadTimeout):
			return last
		}
	}
}

// edited comes back from the editor: it reads the diff again, whatever the
// editor did, with the same file, page and line (setRows).
func (v *DiffView) edited(m *Model, msg fileEdited) tea.Cmd {
	v.editing = false
	var exit *exec.ExitError
	switch {
	case errors.As(msg.err, &exit):
		m.Fail("The editor didn't exit cleanly: " + msg.err.Error())
	case msg.err != nil:
		m.Fail("Couldn't run the editor: " + msg.err.Error())
	case msg.note != "":
		m.Inform(msg.note)
	}
	if msg.id != v.SessionID() {
		return m.Reload()
	}
	return tea.Batch(v.load(m), m.Reload())
}

// sessionNow reads the view's session from the store. It runs on the UI
// goroutine: it is one indexed read, and the editor can't open before it.
func (v *DiffView) sessionNow(m *Model) (store.Session, error) {
	st := m.Store()
	if st == nil {
		return store.Session{}, errors.New("this Focus has no store")
	}
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	if v.out != nil {
		now := *v.out
		var err error
		now.o, now.ended, err = outsideNow(ctx, st, now.o)
		return now.session(v.SessionID()), err
	}
	return st.GetSession(ctx, v.SessionID())
}

// underCursor is the file the selection is on, and its row: a row of the
// file list, or of the opened file's hunks. The row is nil for a file with
// no lines to select, and the file nil when there is none.
func (v *DiffView) underCursor(m *Model) (*diff.File, Row) {
	if m.FocusedPane() == v.panes[filesPane] {
		r, _ := v.files.Selected()
		if row, ok := r.(fileRow); ok {
			return row.f, row
		}
		return nil, nil
	}
	if v.panes[hunksPane].page != hunksPage || v.open == nil {
		return nil, nil
	}
	r, _ := v.hunks.Selected()
	return v.open, r
}

// editLine is the line of the new file that row stands for (Phase 4's plan
// decision 1): a hunk's line, the next line still there for a removed one, a
// hunk's first change for its header, and the file's first change for the
// file. It is kept within the file's total lines, which a removed end, or a
// worktree that has moved on, may leave behind. 0 is no line.
func editLine(row Row, hunks []diff.Hunk, total int) int {
	line := 0
	switch r := row.(type) {
	case lineRow:
		line = newLine(hunks[r.hunk], r.line)
	case hunkRow:
		line = firstChange(r.h)
	default:
		if len(hunks) > 0 {
			line = firstChange(hunks[0])
		}
	}
	return min(line, total)
}

// firstChange is the new file's line for the hunk's first added or removed
// line.
func firstChange(h diff.Hunk) int {
	for i, l := range h.Lines {
		if l.Kind == diff.AddedLine || l.Kind == diff.Removed {
			return newLine(h, i)
		}
	}
	return h.NewStart
}

// newLine is the new file's line for the hunk's line i: its own number, or,
// for a removed line, the next that is still there. "No newline" stands for
// the line before it.
func newLine(h diff.Hunk, i int) int {
	if h.Lines[i].Kind == diff.NoNewline && i > 0 {
		i--
	}
	for _, l := range h.Lines[i:] {
		if l.NewLine > 0 {
			return l.NewLine
		}
	}
	if h.NewLines == 0 {
		// Git gives the line before the hunk.
		return h.NewStart + 1
	}
	return h.NewStart + h.NewLines
}

// worktreeFile is the absolute path of the worktree's file at path, a path
// of the diff. Its error says why there is no such file to open, to follow
// the file's name. A path that leads out of the worktree is refused: the
// file there may be the developer's own checkout's (SC-006).
func worktreeFile(worktree, path string) (string, error) {
	root, err := filepath.EvalSymlinks(worktree)
	if err != nil {
		return "", errors.New("can't be opened: the session's worktree is no longer there")
	}
	outside := errors.New("leads outside the session's worktree, so Focus doesn't open it")
	path = filepath.FromSlash(path)
	if !filepath.IsLocal(path) {
		return "", outside
	}
	file, err := filepath.Abs(filepath.Join(worktree, path))
	if err != nil {
		return "", fmt.Errorf("can't be opened: %w", err)
	}
	real, err := filepath.EvalSymlinks(file)
	if errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Lstat(file); err == nil {
			return "", errors.New("is a link to a file that doesn't exist")
		}
		return "", errors.New("is no longer in the worktree")
	}
	if err != nil {
		return "", fmt.Errorf("can't be opened: %w", err)
	}
	if rel, err := filepath.Rel(root, real); err != nil || !filepath.IsLocal(rel) {
		return "", outside
	}
	fi, err := os.Stat(real)
	switch {
	case err != nil:
		return "", fmt.Errorf("can't be opened: %w", err)
	case fi.IsDir():
		return "", errors.New("is a submodule or a folder, not a file")
	case !fi.Mode().IsRegular():
		return "", errors.New("isn't a regular file")
	}
	return file, nil
}

// countLines counts the file's lines, the last one with or without a
// newline.
func countLines(file string) (int, error) {
	f, err := os.Open(file)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	n, last := 0, byte('\n')
	buf := make([]byte, 64<<10)
	for {
		k, err := f.Read(buf)
		if k > 0 {
			n += bytes.Count(buf[:k], []byte{'\n'})
			last = buf[k-1]
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	if last != '\n' {
		n++
	}
	return n, nil
}

// sameLine is the index in rows, a file's hunks read again, of the row that
// was at old[i]. A hunk's header goes to the hunk nearest by its start in the
// old file, which edits to the new one don't move. For a line, rows above the first difference and below the last one are
// where they were, counted from either end. In between, a line that is in
// the old file keeps its number there, and an added one its text; the line
// nearest by its number in the new file stands for one that is gone.
func sameLine(old []Row, i int, rows []Row) int {
	if was, ok := old[i].(hunkRow); ok {
		return nearestRow(rows, func(r Row) (int, bool) {
			h, ok := r.(hunkRow)
			return h.h.OldStart - was.h.OldStart, ok
		}, i)
	}
	n := min(len(old), len(rows))
	above := 0
	for above < n && sameRow(old[above], rows[above]) {
		above++
	}
	if i < above {
		return i
	}
	below := 0
	for below < n && sameRow(old[len(old)-1-below], rows[len(rows)-1-below]) {
		below++
	}
	if i >= len(old)-below {
		return i + len(rows) - len(old)
	}

	was, ok := old[i].(lineRow)
	if !ok {
		return i
	}
	at := newLineOf(old, i)
	nearest := nearestRow(rows, func(r Row) (int, bool) {
		l, ok := r.(lineRow)
		return l.l.NewLine - at, ok && l.l.NewLine > 0
	}, i)
	if was.l.OldLine > 0 {
		return nearestRow(rows, func(r Row) (int, bool) {
			l, ok := r.(lineRow)
			return 0, ok && l.l.Kind == was.l.Kind && l.l.OldLine == was.l.OldLine
		}, nearest)
	}
	// Only among the rows that changed: elsewhere the same text, such as a
	// closing brace, is another line.
	return above + nearestRow(rows[above:max(above, len(rows)-below)], func(r Row) (int, bool) {
		l, ok := r.(lineRow)
		return l.l.NewLine - at, ok && l.l.Kind == was.l.Kind && l.l.Text == was.l.Text
	}, nearest-above)
}

// sameRow reports whether two rows of a file's hunks show the same, but for
// their numbers.
func sameRow(a, b Row) bool {
	switch a := a.(type) {
	case lineRow:
		b, ok := b.(lineRow)
		return ok && a.l.Kind == b.l.Kind && a.l.Text == b.l.Text
	case hunkRow:
		_, ok := b.(hunkRow)
		return ok
	}
	return a.Text() == b.Text()
}

// newLineOf is the new file's line at row i of a file's hunks: its own, or
// the nearest below or above that has one.
func newLineOf(rows []Row, i int) int {
	for _, step := range []int{1, -1} {
		for j := i; j >= 0 && j < len(rows); j += step {
			if l, ok := rows[j].(lineRow); ok && l.l.NewLine > 0 {
				return l.l.NewLine
			}
		}
	}
	return 0
}

// nearestRow is the index of the row for which away is closest to 0, among
// those it takes, and otherwise when it takes none.
func nearestRow(rows []Row, away func(Row) (int, bool), otherwise int) int {
	best, found := 0, false
	for i, r := range rows {
		d, ok := away(r)
		if !ok {
			continue
		}
		if d = max(d, -d); !found || d < best {
			best, otherwise, found = d, i, true
		}
	}
	return otherwise
}
