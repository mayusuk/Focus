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
	"strings"
	"time"
)

// Store keeps held requests and their answers as small JSON files in a spike
// directory: pending/<session>.json and answers/<session>.json. Phase 1 uses
// the SQLite requests table instead (plan.md K10); files are enough to prove
// the hold.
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

// ErrNoPending means no request is held for the session.
var ErrNoPending = errors.New("no held permission request for this session")

// fileKey turns a session ID into a safe file name.
func fileKey(session string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		}
		return '_'
	}, session)
}

func (s Store) pendingPath(session string) string {
	return filepath.Join(s.Dir, "pending", fileKey(session)+".json")
}

func (s Store) answerPath(session string) string {
	return filepath.Join(s.Dir, "answers", fileKey(session)+".json")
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

// Hold records a held request. Any answer left over from an earlier request
// of the same session is dropped first, so it cannot answer this one.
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
	if err := os.Remove(s.answerPath(req.SessionID)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Pending{}, err
	}
	return p, writeJSON(s.pendingPath(req.SessionID), p)
}

// Clear removes a held request and its answer, if they still belong to id.
func (s Store) Clear(session, id string) {
	var p Pending
	if err := readJSON(s.pendingPath(session), &p); err == nil && p.ID == id {
		os.Remove(s.pendingPath(session))
	}
	var a Answer
	if err := readJSON(s.answerPath(session), &a); err == nil && a.RequestID == id {
		os.Remove(s.answerPath(session))
	}
}

// PendingFor returns the request held for a session.
func (s Store) PendingFor(session string) (Pending, error) {
	var p Pending
	err := readJSON(s.pendingPath(session), &p)
	if errors.Is(err, fs.ErrNotExist) {
		return Pending{}, ErrNoPending
	}
	return p, err
}

// ListPending returns every held request.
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
	return out, nil
}

// Answer answers the request held for a session. It fails when nothing is
// held, so an answer that comes after a release or a timeout is not kept
// around to answer the session's next request.
func (s Store) Answer(session string, d Decision, note string, now time.Time) (Pending, error) {
	p, err := s.PendingFor(session)
	if err != nil {
		return Pending{}, err
	}
	a := Answer{RequestID: p.ID, Decision: d, Note: note, Answered: now.UTC()}
	return p, writeJSON(s.answerPath(session), a)
}

// answerFor returns the answer to request id, or false if there is none yet.
func (s Store) answerFor(session, id string) (Answer, bool) {
	var a Answer
	if err := readJSON(s.answerPath(session), &a); err != nil || a.RequestID != id {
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
