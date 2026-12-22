// Package agent holds the contract every agent CLI's driver meets, and the
// types the drivers share (plan.md, Interfaces, AgentDriver). Each agent's
// driver lives in its own package below this one, so a new agent CLI is a
// new folder; the rules, the store and the TUI never see an agent's own
// names for things.
package agent

import (
	"context"
	"encoding/json"
	"time"

	"github.com/mayusuk/focus/internal/rules"
)

// AgentDriver is one driver per agent CLI: Claude Code and Codex in version
// 1. It is written exactly as plan.md's Interfaces section gives it.
type AgentDriver interface {
	Name() string
	Check(ctx context.Context) (AgentStatus, error) // installed, logged in, models, hooks trusted
	LaunchCommand(s SessionSpec, firstPrompt string) []string
	ResumeCommand(s Session) []string                      // keeps the earlier conversation
	HookPatch(focusBin string) SettingsPatch               // shown to the developer before it is applied
	ParseHook(event string, payload []byte) (Event, error) // input to `focus hook <agent>`
	PermissionAnswer(allow bool, note string) []byte       // what the held hook prints
	Summary(transcriptPath string) (string, error)         // one line, from the transcript
}

// HookRemover is the other half of plan.md K12: `focus hooks remove` takes
// Focus's hooks back out of the agent's settings, and only Focus's. Every
// driver implements it beside AgentDriver, whose plan.md shape has no remove.
type HookRemover interface {
	// RemoveHooksPatch is the change that takes out every hook entry whose
	// command is Focus's, shown to the developer before it is applied.
	RemoveHooksPatch(focusBin string) SettingsPatch
}

// HookTimer is a driver that says how long its agent lets one of Focus's hooks
// run before it kills it: the timeout HookPatch writes for the event, or the
// agent's default. focus hook must be done before then, so a held
// PermissionRequest is released, and a finish check given up, in time. Every
// driver implements it beside AgentDriver.
type HookTimer interface {
	HookTimeout(hook string) time.Duration
}

// InstallChecker is a driver that can say whether its agent CLI is installed
// without the rest of Check, for focus hooks install, which offers no hooks to
// an agent that isn't there. Every driver implements it beside AgentDriver.
type InstallChecker interface {
	// Installed is false only when the CLI is not on PATH. One that is there
	// but fails, or doesn't answer before ctx ends, counts as installed.
	Installed(ctx context.Context) bool
}

// HookTruster is a driver whose agent runs no hook until the developer trusts
// it in the agent itself, as Codex does in /hooks (plan.md K12, R6).
type HookTruster interface {
	// HookTrustStep tells the developer how to trust Focus's hooks.
	HookTrustStep() string
}

// SessionIDTaker is a driver whose agent starts under a session ID Focus
// chooses (SessionSpec.AgentSessionID), as Claude Code does. For any other
// agent Focus stores none at dispatch, and learns it from the first hook
// event that carries one (plan decision 12 of Phase 2).
type SessionIDTaker interface {
	TakesSessionID() bool
}

// PromptResumer is a driver whose agent takes a prompt on the command line
// that resumes a conversation, so the prompt can't arrive before the agent's
// screen is up, as pasted text could (Phase 3 plan decision 1). Any other
// agent is resumed without one.
type PromptResumer interface {
	// ResumePromptCommand is ResumeCommand with a prompt the agent starts
	// on at once.
	ResumePromptCommand(s Session, prompt string) []string
}

// AgentStatus is what Check found out about an agent CLI on this Mac
// (FR-032, US5.3, US12).
type AgentStatus struct {
	Installed bool
	// Version is the CLI's own version string, such as "2.1.353"; empty
	// when it is not installed.
	Version  string
	LoggedIn bool
	// Models are the models Focus offers for the agent: its aliases, then
	// any model the config names.
	Models []string
	// HooksInstalled says whether every hook Focus needs is in the agent's
	// settings, pointing at this focus binary.
	HooksInstalled bool
	// Problems lists what is wrong, each with what to do about it.
	Problems []Problem
}

// Problem is one thing wrong with an agent's setup, and the fix to show.
type Problem struct {
	// Area is the part of the setup the problem is in, so focus doctor
	// shows it on that part's row.
	Area Area
	// Message says what is wrong, such as "Claude Code is not logged in".
	Message string
	// Fix says what to do, such as "Run `claude` once and log in".
	Fix string
	// Warning says the problem may not stop the agent: Focus couldn't
	// tell, or the agent runs but Focus can't see all it does.
	Warning bool
}

// Area is the part of an agent's setup a Problem is in.
type Area int

const (
	// AreaInstall: the agent CLI is missing, or won't run.
	AreaInstall Area = iota + 1
	// AreaLogin: the agent is logged out, or Focus can't tell.
	AreaLogin
	// AreaHooks: Focus's hooks are missing from the agent's settings, run
	// another focus binary, or the settings can't be read.
	AreaHooks
)

// SessionSpec is what a driver needs to start a new session.
type SessionSpec struct {
	// ID is Focus's own ID for the session, which the agent sees as
	// FOCUS_SESSION.
	ID string
	// AgentSessionID is the agent's session ID, chosen by Focus before the
	// launch so it is known before any hook fires (plan decision 9). For
	// Claude Code it must be a UUID. It is empty for an agent that takes
	// none (SessionIDTaker).
	AgentSessionID string
	// Model is the model to start with; empty means the agent's default.
	Model string
}

// Session is a session the driver started earlier, as far as resuming it
// needs.
type Session struct {
	// ID is Focus's own ID for the session.
	ID string
	// AgentSessionID is the agent's own ID for the conversation to resume.
	AgentSessionID string
	// Model is the session's model; empty means the agent's default.
	Model string
}

// Event is one agent hook call, parsed by the agent's driver.
type Event struct {
	// SessionID is Focus's own ID for the session. ParseHook leaves it
	// empty: focus hook fills it from FOCUS_SESSION, which the payload
	// doesn't carry.
	SessionID string
	// AgentSessionID is the agent's own session ID, from the payload.
	AgentSessionID string
	// Hook is the agent's own name for the event, such as "PreToolUse".
	Hook string
	// Kind is the event in the rules' terms. It is 0, which no rules.Kind
	// uses, for an event the rules don't read: an unknown hook, or a known
	// one that says nothing about the session's state. Such an event is
	// still recorded, with its payload.
	Kind rules.Kind
	// RequestID identifies a permission request, so a panel answer is bound
	// to the one request it was given for. Set for KindPermissionRequest,
	// and for tool events that carry an ID.
	RequestID string
	// Tool and ToolInput are the tool a tool or permission event is about,
	// and its input as the agent sent it.
	Tool      string
	ToolInput json.RawMessage
	// OtherChoices says a permission request's own dialog offers more than
	// approve and deny, such as "always allow". The panel still approves or
	// denies it; the other choices need the agent's own dialog (US3.3).
	OtherChoices bool
	// Message is the event's text, if it has one: the prompt, a
	// notification's message, or the agent's last message.
	Message        string
	TranscriptPath string
	Cwd            string
	// Limit is what a KindLimitOrLogin hit.
	Limit rules.LimitKind
	// Exit is how a KindExit ended.
	Exit rules.Exit
	// Raw is the payload as the agent sent it, kept whole so fields Focus
	// doesn't read yet are not lost.
	Raw json.RawMessage
}

// Rules returns the event in the rules' terms, timed at, and false when the
// rules don't read this event.
func (e Event) Rules(at time.Time) (rules.Event, bool) {
	if e.Kind == 0 {
		return rules.Event{}, false
	}
	return rules.Event{Time: at, Kind: e.Kind, Tool: e.Tool, Limit: e.Limit, Exit: e.Exit}, true
}

// DefaultDenyNote is the message a deny carries when the developer gave no
// note: the model always sees why its tool did not run (FINDINGS change 5).
const DefaultDenyNote = "The developer denied this from Focus."
