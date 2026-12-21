package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/store"
)

// statusTimeout is the context deadline for opening and reading the
// database. tmux runs focus status every second while a session is
// attached, so it must not hang the status bar.
const statusTimeout = 500 * time.Millisecond

// status is focus status, which tmux's status bar runs every second while
// a session is attached: it prints the counts on one line, such as
// "Blocked 3 (1 failed) · Review 2" (plan.md, Commands). With no database
// yet it prints zeros. Whatever goes wrong, it prints only
// core.StatusUnavailable, so no error lands in the status bar: the error
// goes to the log, and the exit code is 1. Nothing goes to stderr, even
// when the log can't be written.
//
// A failure that lasts would add the same line every second, so an error
// is logged only when its text differs from the last one logged, or
// statusRelog after it (statusErrorFile keeps the last one). A success
// forgets it, so the next failure is logged again.
func (a *app) status() int {
	r := &run{a: a, start: a.now(), command: "status", quiet: true}
	paths, err := config.DefaultPaths()
	if err == nil {
		var c core.Totals
		c, err = readCounts(paths)
		if err == nil {
			if paths.Dir != "" {
				_ = os.Remove(statusErrorFile(paths))
			}
			fmt.Fprintln(a.stdout, c.StatusLine())
			return exitOK
		}
	}
	if paths.Dir != "" {
		if _, serr := os.Stat(paths.Dir); serr == nil && a.newStatusError(paths, err) {
			r.logPath = paths.Log()
		}
	}
	r.log(core.Result{}, err)
	fmt.Fprintln(a.stdout, core.StatusUnavailable)
	return exitError
}

// statusRelog is how often focus status logs a failure that stays the same.
const statusRelog = time.Minute

// statusErrorFile holds the last failure focus status logged: the time on
// the first line, the error text after it.
func statusErrorFile(paths config.Paths) string {
	return filepath.Join(paths.Dir, "status-error")
}

// newStatusError reports whether err should be logged: its text differs
// from the last failure logged, or that was statusRelog ago or more. When
// it should, it records err as the last failure. If the record can't be
// read or written, it logs, since a duplicate line beats a lost one.
func (a *app) newStatusError(paths config.Paths, err error) bool {
	file := statusErrorFile(paths)
	text := err.Error()
	now := a.now()
	if b, rerr := os.ReadFile(file); rerr == nil {
		when, last, ok := strings.Cut(string(b), "\n")
		if t, perr := time.Parse(time.RFC3339Nano, when); ok && perr == nil &&
			last == text && now.Sub(t) < statusRelog && !now.Before(t) {
			return false
		}
	}
	_ = os.WriteFile(file, []byte(now.UTC().Format(time.RFC3339Nano)+"\n"+text), 0o600)
	return true
}

// readCounts reads the counts from the data directory's database, and
// zeros when there is none yet. It never creates the database.
func readCounts(paths config.Paths) (core.Totals, error) {
	if _, err := os.Stat(paths.DB()); errors.Is(err, fs.ErrNotExist) {
		return core.Totals{}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), statusTimeout)
	defer cancel()
	st, err := store.Open(ctx, paths.DB())
	if err != nil {
		return core.Totals{}, err
	}
	defer st.Close()
	return core.Counts(ctx, st)
}
