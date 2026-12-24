package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/mayusuk/focus/internal/core"
)

// Resuming a Stopped or Failed session (spec.md, US13.1, FR-046; Phase 3 plan
// decisions 1 to 3). u asks for an optional prompt on one line, and resumes
// the selected session with it.

// The questions of a resume; %s is the session.
const (
	// ResumeQuestion asks for the prompt the agent resumes on.
	ResumeQuestion = "resume %s, and tell it (optional): "
	// StartOverQuestion asks before the agent of a session with no earlier
	// conversation starts again on its first prompt.
	StartOverQuestion = "Focus can't continue %s's conversation. Start the agent again in the same worktree with its first prompt? [y/N] "
	// StartInNewWorktreeQuestion is StartOverQuestion for a session whose
	// dispatch got no worktree.
	StartInNewWorktreeQuestion = "%s never got a worktree. Make one and start the agent in it with its first prompt? [y/N] "
)

// The panel's texts about resuming; Keys.Text fills in the keys.
const (
	// ResumeText is under what a Stopped or Failed session shows.
	ResumeText = "{resume} resumes it, with a prompt if you type one."
	// ResumingText is all the panel shows while a resume runs, since the old
	// agent's output no longer counts.
	ResumingText = "Resuming it…"
)

// resumeDone is what a resume did.
type resumeDone struct {
	id, name string
	opts     core.ResumeOptions
	err      error
}

// resume is u: it asks what to tell the selected Stopped or Failed session,
// then resumes it. Enter resumes, with the text as the prompt when there is
// any, and Esc resumes nothing.
func (v *ProjectView) resume(m *Model) tea.Cmd {
	r, ok := v.target(m, "resume", "resume")
	if !ok || v.refuse(m, "resume", r) || !v.canSteer(m) {
		return nil
	}
	id, name := r.sd.session.ID, label(r.sd.session)
	if v.resuming[id] {
		m.Inform(name + " is already being resumed")
		return nil
	}
	if v.occupied(m, id, name) {
		return nil
	}
	return m.StartInput(Prompt{
		Label: fmt.Sprintf(ResumeQuestion, name),
		Enter: "resume",
		OnSubmit: func(m *Model, text string) tea.Cmd {
			if strings.TrimSpace(text) == "" {
				text = ""
			}
			return v.startResume(m, id, name, core.ResumeOptions{Prompt: text})
		},
		OnCancel: func(m *Model) { m.Inform("Nothing resumed") },
	})
}

// startResume resumes session id off the UI goroutine. It has as long as a
// dispatch, which also checks the agent and may fetch.
func (v *ProjectView) startResume(m *Model, id, name string, opts core.ResumeOptions) tea.Cmd {
	if v.resuming == nil {
		v.resuming = map[string]bool{}
	}
	v.resuming[id] = true
	m.Inform("Resuming " + name + "…")
	s := v.opts.Steer
	return tea.Batch(v.forgetOutput(id), func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), DispatchTimeout)
		defer cancel()
		_, err := s.Resume(ctx, id, opts)
		return resumeDone{id: id, name: name, opts: opts, err: err}
	})
}

// forgetOutput drops what the panel read of session id's pane, and any read
// still under way, which may be of the old agent's.
func (v *ProjectView) forgetOutput(id string) tea.Cmd {
	delete(v.peek.output, id)
	if !v.peek.open {
		return nil
	}
	v.peek.gen++
	return v.readPane(v.peek.gen)
}

// receiveResume says what a resume did, or asks whether to start the agent
// over when there is no conversation to go back to.
func (v *ProjectView) receiveResume(m *Model, msg resumeDone) tea.Cmd {
	delete(v.resuming, msg.id)
	cmds := []tea.Cmd{v.forgetOutput(msg.id), m.Reload()}
	var warned *core.ResumeWarning
	switch {
	case errors.As(msg.err, &warned):
		// It did start, so this is no failure, as with a dispatch's warnings.
		m.Inform(fmt.Sprintf("Started %s in a new worktree with its first prompt. %s", msg.name, strings.Join(warned.Warnings, "; ")))
	case msg.err == nil && msg.opts.StartOver:
		m.Inform("Started " + msg.name + " again with its first prompt")
	case msg.err == nil && msg.opts.Prompt != "":
		m.Inform("Resumed " + msg.name + " with your prompt")
	case msg.err == nil:
		m.Inform("Resumed " + msg.name)
	case errors.Is(msg.err, core.ErrNoConversation) && !msg.opts.StartOver:
		if !v.stillOn(m, msg.id) {
			m.Inform(v.text("Nothing resumed: Focus can't continue %s's conversation. {resume} on it asks to start over.", msg.name))
			break
		}
		cmds = append(cmds, v.askStartOver(m, msg))
	case errors.Is(msg.err, core.ErrPromptNotSent):
		m.Fail(v.text("Resumed %s without your text, which its agent doesn't take when it resumes: {reply} replies to it", msg.name))
	default:
		m.Fail(fmt.Sprintf("Couldn't resume %s: %v", msg.name, msg.err))
	}
	return tea.Batch(cmds...)
}

// askStartOver asks whether to start the agent again on its first prompt,
// followed by the text already typed. Only y or yes is a yes.
func (v *ProjectView) askStartOver(m *Model, msg resumeDone) tea.Cmd {
	question := StartOverQuestion
	if r, ok := v.selectedSession(); ok && core.NeverHadWorktree(r.sd.session) {
		question = StartInNewWorktreeQuestion
	}
	return m.StartInput(Prompt{
		Label: fmt.Sprintf(question, msg.name),
		OnSubmit: func(m *Model, text string) tea.Cmd {
			switch strings.ToLower(strings.TrimSpace(text)) {
			case "y", "yes":
				opts := msg.opts
				opts.StartOver = true
				return v.startResume(m, msg.id, msg.name, opts)
			}
			m.Inform("Nothing resumed")
			return nil
		},
		OnCancel: func(m *Model) { m.Inform("Nothing resumed") },
	})
}
