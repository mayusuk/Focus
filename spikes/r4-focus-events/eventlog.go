package main

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// The event log is shared by the program, the tmux hooks and the fallback
// probe, each a separate process, so every record is one short line written
// with a single O_APPEND write:
//
//	<RFC 3339 time, UTC, nanoseconds> TAB <source> TAB <event> TAB <detail>
//
// Sources: "program" (what the program read from its terminal), "tmux-hook"
// (a tmux hook ran) and "probe" (the macOS fallback).
const (
	srcProgram  = "program"
	srcTmuxHook = "tmux-hook"
	srcProbe    = "probe"
)

type logRecord struct {
	Time   time.Time
	Source string
	Event  string
	Detail string
}

func (r logRecord) String() string {
	return strings.Join([]string{r.Time.UTC().Format(time.RFC3339Nano), r.Source, r.Event, clean(r.Detail)}, "\t")
}

// clean keeps a detail on one line and free of the field separator.
func clean(s string) string {
	return strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(s)
}

func parseLogLine(line string) (logRecord, error) {
	f := strings.SplitN(strings.TrimRight(line, "\r\n"), "\t", 4)
	if len(f) != 4 {
		return logRecord{}, fmt.Errorf("log line has %d fields, want 4: %q", len(f), line)
	}
	t, err := time.Parse(time.RFC3339Nano, f[0])
	if err != nil {
		return logRecord{}, fmt.Errorf("log line time: %w", err)
	}
	return logRecord{Time: t, Source: f[1], Event: f[2], Detail: f[3]}, nil
}

// readLog reads every well-formed record in the log.
func readLog(path string) ([]logRecord, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var recs []logRecord
	for _, line := range strings.Split(string(b), "\n") {
		if line == "" {
			continue
		}
		if r, err := parseLogLine(line); err == nil {
			recs = append(recs, r)
		}
	}
	return recs, nil
}

type eventLog struct {
	mu   sync.Mutex
	path string
	now  func() time.Time
}

func newEventLog(path string) *eventLog { return &eventLog{path: path, now: time.Now} }

// add appends one record and returns it. With no path it only returns it.
func (l *eventLog) add(source, event, detail string) (logRecord, error) {
	r := logRecord{Time: l.now(), Source: source, Event: event, Detail: detail}
	if l.path == "" {
		return r, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return r, err
	}
	_, err = f.WriteString(r.String() + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return r, err
}
