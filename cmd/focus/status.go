package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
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
// goes to the log, and the exit code is 1.
func (a *app) status() int {
	r := &run{a: a, start: a.now(), command: "status"}
	paths, err := config.DefaultPaths()
	if err == nil {
		var c core.Totals
		c, err = readCounts(paths)
		if err == nil {
			fmt.Fprintln(a.stdout, c.StatusLine())
			return exitOK
		}
	}
	if paths.Dir != "" {
		if _, serr := os.Stat(paths.Dir); serr == nil {
			r.logPath = paths.Log()
		}
	}
	r.log(core.Result{}, err)
	fmt.Fprintln(a.stdout, core.StatusUnavailable)
	return exitError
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
