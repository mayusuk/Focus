package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Store keeps held requests and their answers as small JSON files in a spike
// directory: pending/<request>.json and answers/<request>.json. Files are
// keyed by request ID, not session ID, so two requests held at once in one
// session (parallel tool calls, or subagents sharing the session) each wait
// for their own answer. Phase 1 uses the SQLite requests table instead
// (plan.md K10); files are enough to prove the hold.
type Store struct{ Dir string }

// Pending is a held request, as the panel would show it.
type Pending struct {
	ID        string    `json:"id"`
	Agent     string    `json:"agent"`
	SessionID string    `json:"session_id"`
	Tool      string    `json:"tool"`
	Summary   string    `json:"summary"`
	Cwd       string    `json:"cwd,omitempty"`
	PID       int       `json:"pid"`
	Created   time.Time `json:"created"`
}

// Answer is the panel's answer to one held request.
type Answer struct {
	RequestID string    `json:"request_id"`
	Decision  Decision  `json:"decision"`
	Note      string    `json:"note,omitempty"`
	Answered  time.Time `json:"answered"`
}

// ErrNoPending means no request is held for the session or request ID.
var ErrNoPending = errors.New("no held permission request for this session")

// ErrAmbiguous means a session has more than one request held, so an answer
// must name the request ID.
var ErrAmbiguous = errors.New("more than one permission request held for this session; answer by request ID")

// fileKey turns an ID into a safe file name.
func fileKey(id string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		}
		return '_'
	}, id)
}

func (s Store) pendingPath(id string) string {
	return filepath.Join(s.Dir, "pending", fileKey(id)+".json")
}

func (s Store) answerPath(id string) string {
	return filepath.Join(s.Dir, "answers", fileKey(id)+".json")
}

// writeJSON writes v atomically, so a reader never sees half a file.
func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Hold records a held request under a fresh request ID. Requests already
// held for the same session are left alone: each waits for its own answer.
func (s Store) Hold(req Request, now time.Time) (Pending, error) {
	p := Pending{
		ID:        newID(),
		Agent:     req.Agent,
		SessionID: req.SessionID,
		Tool:      req.Tool,
		Summary:   req.Summary(),
		Cwd:       req.Cwd,
		PID:       os.Getpid(),
		Created:   now.UTC(),
	}
	return p, writeJSON(s.pendingPath(p.ID), p)
}

// Clear removes a held request and its answer.
func (s Store) Clear(id string) {
	os.Remove(s.pendingPath(id))
	os.Remove(s.answerPath(id))
}

// PendingFor returns the requests held for a session, oldest first.
func (s Store) PendingFor(session string) ([]Pending, error) {
	all, err := s.ListPending()
	if err != nil {
		return nil, err
	}
	var out []Pending
	for _, p := range all {
		if p.SessionID == session {
			out = append(out, p)
		}
	}
	return out, nil
}

// Find returns the held request that target names: a request ID, or a
// session ID with exactly one request held. A session with several held
// requests is ErrAmbiguous; nothing held is ErrNoPending.
func (s Store) Find(target string) (Pending, error) {
	var p Pending
	err := readJSON(s.pendingPath(target), &p)
	if err == nil && p.ID == target {
		return p, nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Pending{}, err
	}
	ps, err := s.PendingFor(target)
	if err != nil {
		return Pending{}, err
	}
	switch len(ps) {
	case 0:
		return Pending{}, ErrNoPending
	case 1:
		return ps[0], nil
	}
	ids := make([]string, len(ps))
	for i, p := range ps {
		ids[i] = p.ID
	}
	return Pending{}, fmt.Errorf("%w (%s)", ErrAmbiguous, strings.Join(ids, ", "))
}

// ListPending returns every held request, oldest first.
func (s Store) ListPending() ([]Pending, error) {
	paths, err := filepath.Glob(filepath.Join(s.Dir, "pending", "*.json"))
	if err != nil {
		return nil, err
	}
	var out []Pending
	for _, path := range paths {
		var p Pending
		if err := readJSON(path, &p); err == nil {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out, nil
}

// Answer answers the held request that target names (see Find). It fails
// when nothing is held, so an answer that comes after a release or a timeout
// is never kept around. If the request is released while the answer is being
// written, the answer is removed again.
func (s Store) Answer(target string, d Decision, note string, now time.Time) (Pending, error) {
	p, err := s.Find(target)
	if err != nil {
		return Pending{}, err
	}
	a := Answer{RequestID: p.ID, Decision: d, Note: note, Answered: now.UTC()}
	if err := writeJSON(s.answerPath(p.ID), a); err != nil {
		return Pending{}, err
	}
	if _, err := os.Stat(s.pendingPath(p.ID)); errors.Is(err, fs.ErrNotExist) {
		os.Remove(s.answerPath(p.ID))
		return Pending{}, ErrNoPending
	}
	return p, nil
}

// answerFor returns the answer to request id, or false if there is none yet.
func (s Store) answerFor(id string) (Answer, bool) {
	var a Answer
	if err := readJSON(s.answerPath(id), &a); err != nil || a.RequestID != id {
		return Answer{}, false
	}
	return a, true
}

// Capture saves a raw hook payload, so the owner's manual check records real
// samples for testdata/.
func (s Store) Capture(agent string, payload []byte, now time.Time) (string, error) {
	path := filepath.Join(s.Dir, "captured", fmt.Sprintf("%s-%d.json", agent, now.UnixNano()))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	return path, os.WriteFile(path, payload, 0o600)
}
