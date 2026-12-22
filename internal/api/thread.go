package api

import (
	"encoding/json"
	"fmt"
	"strings"
)

// VirtualAgentKind is the agent_kind of a VIRTUAL thread — a pure grouping node
// in the thread tree with NO agent, pane, or transcript. It exists so threads
// can be parented under something that is not (yet) a real thread; all record
// machinery (tree, reparent, hold inheritance, tags, archive, mesh sync) applies
// unchanged. It is deliberately NOT a valid agents.Kind: every agent-shaped code
// path that parses the kind refuses it loudly, so an unguarded path fails closed
// instead of doing something plausible-but-wrong. `thread realize` converts a
// virtual thread in place into a real (never-started headless) one.
const VirtualAgentKind = "virtual"

// DividerAgentKind is the agent_kind of a DIVIDER — a purely visual node the TUI
// renders as a horizontal rule (with an optional label) to separate groups of
// manually-ordered threads. Like a virtual thread it has NO agent, pane, or
// transcript, and is NOT a valid agents.Kind (every agent-shaped path refuses it
// loudly). Unlike a virtual thread it is childless and lives ONLY in the pinned
// block — it always carries a PinOrder and cannot be un-pinned (delete it to
// remove it).
const DividerAgentKind = "divider"

// ShellAgentKind is the agent_kind of a SHELL thread — a tracked tmux SESSION.
// Its durable content is its working directory, the way an agent thread's is its
// conversation: headful means a live session carrying its @sesh-shell-id marker
// exists, headless means it is a remembered place, and "reviving" it is
// `new-session -c <cwd>`. It has a runtime but NO conversation, which is what
// makes it different in kind from virtual/divider (see HasConversation). Like
// them it is deliberately NOT a valid agents.Kind, so any agent path that parses
// the kind fails closed rather than doing something plausible-but-wrong.
// See _dev/SHELL.md.
const ShellAgentKind = "shell"

// The node taxonomy is TWO independent questions, and conflating them is how a
// gate ends up keyed on the wrong axis:
//
//	kind                    has runtime?   has conversation?
//	claude / codex / pi          ✔                ✔
//	shell                        ✔                ✘
//	virtual                      ✘                ✘
//	divider                      ✘                ✘
//
// Refuse CONVERSATION-shaped verbs (fork, transcript, send-headless, resume as an
// agent, --model, adopt, agent-session stamping, report-state) with
// HasConversation; refuse RUNTIME-shaped ones (enter/nav, stop, capture) with
// HasRuntime. A shell thread is the reason these are separate predicates: it is
// enterable and killable but has nothing to fork or transcribe.

// HasConversation reports whether a kind owns an agent conversation — a
// transcript, a resumable session id, a model.
func HasConversation(kind string) bool {
	return kind != VirtualAgentKind && kind != DividerAgentKind && kind != ShellAgentKind
}

// HasRuntime reports whether a kind can have something LIVE to enter: an agent
// pane, or (for a shell thread) a tmux session.
func HasRuntime(kind string) bool {
	return kind != VirtualAgentKind && kind != DividerAgentKind
}

// NonAgentKind reports whether an agent_kind is one of the node kinds that have
// NO conversation — a virtual grouping node, a divider, or a shell thread. It is
// the inverse of HasConversation; prefer HasConversation/HasRuntime at new call
// sites, which say which axis is meant.
func NonAgentKind(kind string) bool {
	return !HasConversation(kind)
}

// Thread is the persistent thread record. Pane and runtime state are NOT stored
// here — they are resolved live (see ThreadStatusResponse).
type Thread struct {
	ID            string   `json:"id"`
	Machine       string   `json:"machine"`
	SessionName   string   `json:"session_name"`
	Cwd           string   `json:"cwd"`
	AgentKind     string   `json:"agent_kind"`
	Name          string   `json:"name"`
	Tags          []string `json:"tags"`
	CreatedAtUnix int64    `json:"created_at_unix"`
	// Parent is the parent thread's id ('' = root) — the tree the TUI renders.
	Parent string `json:"parent,omitempty"`
	// Notify gates the user's notification hooks for this thread (hooks receive
	// SESH_NOTIFY=0/1; the daemon never decides what a notification IS).
	Notify bool `json:"notify"`
	// Meta is arbitrary per-thread KV ([[tui.views]] meta.<key> predicates,
	// scripts). Mutated via thread meta set/unset.
	Meta map[string]string `json:"meta,omitempty"`
	// AgentSessionID is the agent's own conversation id (captured at/after spawn;
	// what makes resume possible).
	AgentSessionID string `json:"agent_session_id,omitempty"`
	// HeadlessStarted is true once the CONVERSATION has begun — a headed spawn sets
	// it at launch, a headless thread on its first turn. It picks resume-vs-create
	// semantics for headless turns; it is NOT a headless/headful mode bit (that is
	// inferred from runtime — see Activity).
	HeadlessStarted bool `json:"headless_started,omitempty"`
	// Archived hides the thread from the active list (record kept).
	Archived bool `json:"archived,omitempty"`
	// ArchivedAtUnix is the unix time the thread was most recently archived; 0
	// while un-archived. Stamped by the OWNING daemon on the archive transition,
	// preserved across an idempotent re-archive, cleared to 0 on un-archive. The
	// TUI's archived view orders by it (most recently archived first).
	ArchivedAtUnix int64 `json:"archived_at_unix,omitempty"`
	// Model is the agent model pinned to this thread (opaque pass-through, e.g.
	// "haiku", "anthropic/claude-opus-4-8", "gpt-5.5"). '' = the agent's own
	// default. Applied on headed spawn, resume, and every headless turn; a per-turn
	// override (send-headless --model) does NOT change it.
	Model string `json:"model,omitempty"`
	// ContextHash identifies the thread's custom context (schema 60; see
	// context.go): non-empty = the thread has one. The text itself is fetched from
	// the owner on demand, so rows stay small.
	ContextHash string `json:"context_hash,omitempty"`
	// EnvCount is how many environment variables the thread carries (schema 62; see
	// env.go). The values are fetched from the owner on demand and never replicate.
	EnvCount int `json:"env_count,omitempty"`
	// McpArgs maps an MCP server to the arguments this thread adds to that server's
	// global entry (schema 63; see mcparg.go). Not inherited by a fork.
	McpArgs map[string][]string `json:"mcp_args,omitempty"`
	// TurnError says why the thread's last headless turn failed (schema 64): capped,
	// and without the thread's env values. Empty when it succeeded, while a new turn
	// runs, and once the thread has been started in a pane.
	TurnError string `json:"turn_error,omitempty"`
	// IdleStop is the thread's own override of its machine's [idle_stop] after
	// (schema 66, _dev/IDLE_STOP.md): '' = use the machine's limit, "never" = never
	// stop it automatically, or a Go duration ("48h") = this limit instead.
	IdleStop string `json:"idle_stop,omitempty"`
	// IdleStoppedAtUnix / IdleStoppedReason record the last time the owning daemon
	// stopped the thread for being idle (schema 66), e.g. "idle 24h3m (limit 24h)".
	// Cleared when the thread next starts, so they describe the current stop only.
	IdleStoppedAtUnix int64  `json:"idle_stopped_at_unix,omitempty"`
	IdleStoppedReason string `json:"idle_stopped_reason,omitempty"`
	// OnHoldUntilUnix parks a thread until a future instant: while now < this value
	// the thread is "on hold" and hidden from the default active view. 0 = not on
	// hold. The caller supplies the absolute instant (the TUI computes "start of
	// tomorrow" for a plain hold, or parses an explicit date); the OWNING daemon
	// derives the live OnHold flag against ITS clock. Auto-expires — once the instant
	// passes the thread silently returns to the active view (no explicit unhold).
	OnHoldUntilUnix int64 `json:"on_hold_until_unix,omitempty"`
	// HoldReleaseUntilUnix is the RELEASE deadline (schema 48): while now < this
	// value the thread ignores every ANCESTOR's hold, and the inheritance chain
	// STOPS here — so its own subtree is freed with it. This is the escape hatch
	// for the max() rule: without it a child could never be active while its
	// parent was parked (clearing its own hold left it held and said nothing).
	// Mutually exclusive with OnHoldUntilUnix — setting either zeroes the other,
	// so a thread is exactly one of held / released / neither (inherit). Dated on
	// the same clock as a hold, so it AUTO-EXPIRES: the next parking round parks
	// the thread again like everything else, and a release can never silently
	// exempt a thread forever. Own holds are unaffected — a released thread that
	// is then held itself is held.
	HoldReleaseUntilUnix int64 `json:"hold_release_until_unix,omitempty"`
	// PinOrder is the manual-ordering sort key. nil = not pinned (the thread sits in
	// the auto-sorted block); non-nil = pinned, rendered ABOVE the auto block ordered
	// by this key ascending. Only TOP-LEVEL (parentless) threads may be pinned; a
	// divider always carries one. The value is a fractional float computed CLIENT-SIDE
	// from the merged cross-machine view (the daemon is a pure setter, like hold), so
	// pinning/reordering is a single write to one owner and never renumbers siblings
	// (which may live on offline machines). Cleared when the thread is archived or
	// reparented under another thread.
	PinOrder *float64 `json:"pin_order,omitempty"`
	// Flagged marks the thread as needing the user's attention (schema 44). Set
	// AUTOMATICALLY by the owning daemon when a turn ends or the agent stalls on
	// a question/approval while the session is unattended (in-agent reporter
	// events; the busy→idle heuristic edge only for agents opted in via [flags]),
	// or MANUALLY (thread flag / the TUI key). NEVER auto-cleared — a flag stays
	// until the user unflags it (Lukas 2026-07-23; explicitness over convenience).
	Flagged bool `json:"flagged,omitempty"`
	// FlagReason optionally says WHY the thread auto-flagged (e.g. the question
	// claude asked). Cleared with the flag. Empty for manual flags.
	FlagReason string `json:"flag_reason,omitempty"`
	// FlagDisabled suppresses AUTO-flagging for this thread (e.g. children a
	// parent thread monitors — their turn ends are the parent's business).
	// Manually flagging a flag-disabled thread RE-ENABLES flagging and flags it
	// (one simple rule — no auto-vs-manual provenance bit).
	FlagDisabled bool `json:"flag_disabled,omitempty"`
}

// The live runtime state of a thread is two ORTHOGONAL axes, each from a
// distinct signal (per the Phase 3b design decision; see _dev/SPEC.md §3):
//
//   - Activity   from pane content-diff (working/waiting), the headless turn
//     registry (working), and pane/turn absence (idle)
//   - Attachment from `tmux list-clients`
//
// They are orthogonal because a detached agent can still be working, and a
// not-currently-viewed idle agent still needs input. ticket needs-input is
// derived from Activity == waiting REGARDLESS of attachment.

// The thread's runtime state is TWO ORTHOGONAL AXES (plus Attachment below) —
// never a fused enum (the old activity values "waiting"/"idle" each secretly
// encoded a (head,busy) pair, and "working" erased the head axis entirely):
//
//	head — the FORM of the runtime:
//	         headful  = a live tmux pane runs the agent
//	         headless = no pane (a turn process may or may not be in flight)
//	busy — whether a turn is executing right now:
//	         busy = a live pane that is actively changing (content-diff), OR a
//	                headless turn process in flight (the turn registry)
//	         idle = not executing: a pane at its prompt (headful) or no
//	                runtime at all (headless)
//
// The four states: headful·busy (pane mid-turn), headful·idle (agent at its
// prompt, blocked on the human), headless·busy (turn in flight — nothing to
// enter), headless·idle (no runtime — revive with resume/headful, or run a
// turn with send-headless). Both axes are strings so an unrecognized value
// from a version-skewed peer renders as a loud "?" on exactly that axis.

// Head is the runtime-form axis.
type Head string

const (
	Headful  Head = "headful"
	Headless Head = "headless"
)

// Busy is the execution axis.
type Busy string

const (
	BusyBusy Busy = "busy"
	BusyIdle Busy = "idle"
)

// Attachment is whether any tmux client is attached to the thread's session.
type Attachment string

const (
	Attached Attachment = "attached"
	Detached Attachment = "detached"
)

// StateAuthority says WHICH mechanism decided a headful thread's busy axis: an
// in-agent reporter ("reported" — exact, via POST /v1/threads/report-state) or
// the pane content-diff heuristic ("heuristic" — the floor). Omitted = unknown:
// a pre-43 peer's row, a headless thread (its busy comes from the daemon-owned
// turn registry, which needs no authority label), or the grid's on-demand
// fallback path (which never runs the rolling probe). Degradation from reported
// to heuristic must always be VISIBLE through this field, never silent. See
// _dev/STATE_AUTHORITY.md (schema 43).
type StateAuthority string

const (
	AuthorityReported  StateAuthority = "reported"
	AuthorityHeuristic StateAuthority = "heuristic"
)

// BackgroundState is the background work an agent has in flight while no turn
// is running (schema 65, issue #24): work the harness itself tracks and will
// wake the agent for, or that the agent will come back to. A thread whose
// reporter says it has background TASKS reads busy — a background shell,
// Monitor or subagent means the thread is not finished. Wake-ups do not make
// it busy: each one runs a real turn, which is busy on its own and resets the
// thread's activity; they are carried so a view can show "next wake".
//
// Only an in-agent reporter can know this (claude's Stop hook carries it), so
// nil means NOT REPORTED — a thread on the heuristic floor, a harness that does
// not report it, or a claude too old to send it — never "nothing running". A
// non-nil value with empty lists is a positive report of nothing in flight.
type BackgroundState struct {
	Tasks   []BackgroundTask   `json:"tasks"`
	Wakeups []BackgroundWakeup `json:"wakeups"`
}

// BackgroundTask is one in-flight piece of background work, in the harness's
// own vocabulary (claude: shell, monitor, local_agent, mcp_task, ...).
type BackgroundTask struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Status      string `json:"status,omitempty"`
	Description string `json:"description,omitempty"`
}

// BackgroundWakeup is a scheduled in-session wake-up (claude: ScheduleWakeup,
// CronCreate, /loop). It lives inside the agent process and dies with it.
type BackgroundWakeup struct {
	ID        string `json:"id"`
	Schedule  string `json:"schedule"`
	Recurring bool   `json:"recurring,omitempty"`
}

// HasTasks reports whether any background task is in flight (nil-safe).
func (b *BackgroundState) HasTasks() bool { return b != nil && len(b.Tasks) > 0 }

// Summary is a one-line human rendering: "1 shell: npm run dev",
// "3 tasks (shell, monitor)", "1 wake-up (*/20 * * * *)"; "none" for a
// positive empty report and "not reported" for nil.
func (b *BackgroundState) Summary() string {
	if b == nil {
		return "not reported"
	}
	var parts []string
	switch n := len(b.Tasks); {
	case n == 1:
		t := b.Tasks[0]
		s := "1 " + t.Type
		if t.Description != "" {
			s += ": " + t.Description
		}
		parts = append(parts, s)
	case n > 1:
		var types []string
		seen := map[string]bool{}
		for _, t := range b.Tasks {
			if !seen[t.Type] {
				seen[t.Type] = true
				types = append(types, t.Type)
			}
		}
		parts = append(parts, fmt.Sprintf("%d tasks (%s)", n, strings.Join(types, ", ")))
	}
	switch n := len(b.Wakeups); {
	case n == 1:
		parts = append(parts, "1 wake-up ("+b.Wakeups[0].Schedule+")")
	case n > 1:
		parts = append(parts, fmt.Sprintf("%d wake-ups", n))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, " + ")
}

// NewThreadRequest is the body of POST /v1/threads.
type NewThreadRequest struct {
	// Agent is claude | codex | pi. Empty resolves to the owning daemon's
	// configured [defaults] agent; if that is also empty, creation is refused.
	// Forks instead inherit their source's agent, and virtual/divider nodes have none.
	Agent    string `json:"agent"`
	Name     string `json:"name"`               // thread name (also seeds session name)
	Cwd      string `json:"cwd"`                // absolute start dir
	Headless bool   `json:"headless,omitempty"` // headless (no window) vs headed
	Parent   string `json:"parent,omitempty"`   // parent thread id ('' = root); must exist
	// ForkFrom branches an EXISTING thread's conversation: the source
	// transcript's prefix (through MessageID assistant turns; 0 = all) is
	// copied under a fresh agent session id and the new thread resumes from
	// that point. Headless-born; the source is untouched.
	ForkFrom  string `json:"fork_from,omitempty"`
	MessageID int    `json:"message_id,omitempty"`
	// Mode overrides the [spawn] launch mode for this spawn (yolo|default|
	// sandbox; '' = the config default).
	Mode string `json:"mode,omitempty"`
	// ParentShell opts INTO parenting the new thread under the SHELL THREAD whose
	// session hosts it (--into-session/--into-window/--into-pane), so the agents
	// you start inside a box's shell session become its children.
	//
	// OFF by default and deliberately last in the precedence chain: an explicit
	// Parent wins, then the caller's own SESH_THREAD_ID inference, and only then
	// this. It therefore only ever applies to a thread that would otherwise be a
	// ROOT — a thread that already has a parent is never re-parented. It is also
	// never retroactive: promoting a session that already hosts agent threads
	// does not touch their parents.
	ParentShell bool `json:"parent_shell,omitempty"`
	// Model pins the agent model for this thread (opaque pass-through; '' = the
	// agent's default). Stored on the record and applied to every later spawn/turn.
	Model string `json:"model,omitempty"`
	// Env sets environment variables on the new thread, over any it inherits. A
	// thread inherits the variables of its fork source, else its EnvFrom, else its
	// parent, unless NoInheritEnv is set.
	Env          map[string]string `json:"env,omitempty"`
	NoInheritEnv bool              `json:"no_inherit_env,omitempty"`
	// EnvFrom names the thread to inherit from when the new thread has no parent:
	// `delegate`'s caller, whose worker is a root thread.
	EnvFrom string `json:"env_from,omitempty"`
	// McpArgs sets the new thread's MCP arguments (see mcparg.go). A fork starts with
	// only these: it does not inherit its source's.
	McpArgs map[string][]string `json:"mcp_args,omitempty"`
	// Msg, for headed spawns, is an initial prompt sent once the agent is
	// READY (the daemon waits for the pane asynchronously — never the blank-
	// pane race; a delivery failure is loud in the daemon log).
	Msg string `json:"msg,omitempty"`
	// Placement (headed only; mutually exclusive; empty = own new session).
	// A session may host many threads — runtime identity is the pane's marker.
	//   IntoSession: add the thread as a new WINDOW of an existing session.
	//   IntoWindow:  split target (pane/window) — the thread is a new pane beside it.
	//   IntoPane:    register-then-exec — bind the thread to an EXISTING shell pane
	//                and return LaunchCommand/LaunchEnv for the caller to exec in
	//                place (the daemon does NOT spawn). The pane must hold no agent.
	IntoSession string `json:"into_session,omitempty"`
	IntoWindow  string `json:"into_window,omitempty"`
	IntoPane    string `json:"into_pane,omitempty"`
	// Virtual creates a VIRTUAL thread — a pure grouping node (agent_kind
	// "virtual", no agent/pane/transcript) for parenting other threads under.
	// Mutually exclusive with every agent-shaped field (agent, headless,
	// fork_from, placement, msg, mode, model) — all refused loudly. Cwd is
	// OPTIONAL here (kept as the default for a later realize).
	Virtual bool `json:"virtual,omitempty"`
	// Divider creates a DIVIDER node — a visual horizontal rule in the pinned
	// block (agent_kind "divider", no agent/pane/transcript/children). Mutually
	// exclusive with every agent-shaped field (all refused loudly); Cwd is ignored.
	// Name is the optional label. A divider is created straight into the manual
	// order, so PinOrder MUST be set (the client computes it from the merged view).
	Divider bool `json:"divider,omitempty"`
	// PinOrder places a newly-created DIVIDER in the manual order (the client-side
	// fractional key). Ignored for non-divider spawns (a normal thread is pinned
	// after creation via POST /v1/threads/pin).
	PinOrder *float64 `json:"pin_order,omitempty"`
}

// PinThreadRequest is the body of POST /v1/threads/pin. PinOrder non-nil PINS or
// repositions the thread at that manual-order key; nil UNPINS it (removes the
// manual ordering). The caller supplies the absolute float — the daemon is a pure
// setter (the fractional math is client-side, over the merged cross-machine view).
// Refused loudly for a thread that has a parent (only top-level threads can be
// pinned) and for un-pinning a divider (delete it instead).
type PinThreadRequest struct {
	ID       string   `json:"id"`
	PinOrder *float64 `json:"pin_order,omitempty"`
}

// RealizeThreadRequest is the body of POST /v1/threads/realize: convert a
// VIRTUAL thread in place into a real one. The result is exactly a fresh
// never-started headless thread (agent kind set, session id pre-minted for
// pi/claude, no conversation until the first turn) — id, children, tags, holds
// and ticket bindings all survive because nothing but the record changes.
type RealizeThreadRequest struct {
	ID    string `json:"id"`
	Agent string `json:"agent"` // claude | codex | pi (never "virtual")
	// Cwd ('' = keep the record's stored cwd). A cwd must exist by realize time
	// (agents need one); missing both is a loud refusal.
	Cwd string `json:"cwd,omitempty"`
	// Model pins the agent model (opaque pass-through; '' = the agent's default).
	Model string `json:"model,omitempty"`
}

// ReparentThreadRequest re-parents a thread (” = make it a root).
type ReparentThreadRequest struct {
	ID     string `json:"id"`
	Parent string `json:"parent"`
}

// ThreadResponse wraps a single thread. For an `--into-pane` (register-then-exec)
// spawn the daemon does NOT launch the agent — it returns the exact command and
// env for the caller to exec in place; LaunchCommand is empty for every other spawn.
type ThreadResponse struct {
	Schema        int               `json:"schema"`
	Thread        Thread            `json:"thread"`
	LaunchCommand string            `json:"launch_command,omitempty"`
	LaunchEnv     map[string]string `json:"launch_env,omitempty"`
}

// ThreadListResponse is returned by GET /v1/threads.
type ThreadListResponse struct {
	Schema  int      `json:"schema"`
	Threads []Thread `json:"threads"`
	// Unreachable lists peer machines that could not be reached during an
	// all-machines fan-out (offline peers are an expected state, not an error —
	// but they are reported, never silently dropped).
	Unreachable []string `json:"unreachable,omitempty"`
}

// ThreadSendRequest is the body of POST /v1/threads/send (headful send: deliver
// a message into the thread's live pane and submit it).
type ThreadSendRequest struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	// Mode overrides the [spawn] mode for a HEADLESS turn ('' = config).
	Mode string `json:"mode,omitempty"`
	// Model overrides the thread's pinned model for THIS headless turn only ('' =
	// use the thread's stored model). The thread record is not changed.
	Model string `json:"model,omitempty"`
	// Pane / Window address a SPECIFIC pane of a SHELL thread's session. A shell
	// thread's runtime is a whole session, which may hold many panes, so unlike an
	// agent thread (one marked pane) "where does this text go?" is a real
	// question. Default: the session's ACTIVE pane. Pane is a tmux pane id
	// ("%12"); Window is a window index, meaning that window's active pane.
	// Both are refused on an agent thread, whose target is its marker.
	Pane   string `json:"pane,omitempty"`
	Window *int   `json:"window,omitempty"`
	// The typing guard (schema 49, _dev/SCHEDULING.md §6.5.1). A pane paste is
	// appended to whatever a viewer has half-typed and SUBMITTED with it, so a
	// delivery into a pane whose session saw client input within RespectTypingMs
	// is held until the pane has been quiet that long. nil = the owning daemon's
	// [send] respect_typing; 0 = paste now regardless. TypingDeadlineMs bounds a
	// held delivery (nil = [send] respect_typing_deadline); when it lapses the
	// daemon FAILS the delivery loudly and auto-flags the thread rather than
	// pasting anyway. OnTyping picks what a held delivery does: "defer" (the
	// default — the daemon queues it, pastes when quiet, and the response says
	// so), "wait" (the daemon blocks up to TypingWaitMs, server-capped, and a
	// still-typing pane returns typing=true WITHOUT queueing, so a caller that
	// wants to block loops), or "skip" (a typing pane is a loud refusal, nothing
	// queued — for periodic senders with a next occurrence).
	RespectTypingMs  *int   `json:"respect_typing_ms,omitempty"`
	TypingDeadlineMs *int   `json:"typing_deadline_ms,omitempty"`
	OnTyping         string `json:"on_typing,omitempty"`
	TypingWaitMs     int    `json:"typing_wait_ms,omitempty"`
}

// OnTyping values for ThreadSendRequest.OnTyping.
const (
	OnTypingDefer = "defer"
	OnTypingWait  = "wait"
	OnTypingSkip  = "skip"
)

// ThreadSendResponse is the body of POST /v1/threads/send (and
// /v1/tickets/send-prompt). Sent carries the thread id when the text landed in
// the pane — the pre-49 shape, kept — and is empty otherwise: Deferred means the
// daemon holds the delivery for a quiet pane (until DeadlineUnix, then it flags);
// Typing means a "wait"-mode caller's budget ran out with the viewer still at the
// keyboard and nothing was queued (loop, or give up). InputAgoSec is how long
// ago the session last saw viewer input when the decision was made. HeldReason
// (schema 74) says why a Deferred delivery is held: "typing" (a viewer is at the
// keyboard) or "blocked" (the agent has a dialog open; delivered once it
// unblocks or the turn ends, and the deadline runs only after that).
type ThreadSendResponse struct {
	Schema       int    `json:"schema"`
	ID           string `json:"id"`
	Sent         string `json:"sent,omitempty"`
	Deferred     bool   `json:"deferred,omitempty"`
	Typing       bool   `json:"typing,omitempty"`
	HeldReason   string `json:"held_reason,omitempty"`
	InputAgoSec  int64  `json:"input_ago_sec,omitempty"`
	DeadlineUnix int64  `json:"deadline_unix,omitempty"`
	// QueueSeq (schema 75) is set when a HEADLESS thread (no live pane) took the
	// message through its queue: Sent is the id when the message's turn started at
	// once; otherwise Deferred is true, HeldReason is HeldReasonTurn, and the message
	// runs as a later turn in seq order. Either way QueueSeq names the message.
	QueueSeq int64 `json:"queue_seq,omitempty"`
}

// HeldReasonTurn is a ThreadSendResponse.HeldReason for a message queued behind a
// headless thread's in-flight turn (schema 75).
const HeldReasonTurn = "turn"

// QueuedMessage is one message waiting for a headless thread's turn (schema 75).
type QueuedMessage struct {
	Seq          int64  `json:"seq"`
	Sender       string `json:"sender"`
	Text         string `json:"text"`
	QueuedAtUnix int64  `json:"queued_at_unix"`
}

// ThreadQueueResponse is the body of GET /v1/threads/queue?id= (schema 75): the
// messages waiting for a headless thread, oldest first, and whether a turn is in
// flight now (the queue drains when it ends).
type ThreadQueueResponse struct {
	Schema   int             `json:"schema"`
	ID       string          `json:"id"`
	Working  bool            `json:"working"`
	Messages []QueuedMessage `json:"messages"`
	// Undelivered (schema 76) are pastes into a live pane that could not be delivered:
	// the pane stayed in use past the deadline, or the thread changed underneath. The
	// text is kept until resent (ThreadQueueResendRequest) or dropped.
	Undelivered []UndeliveredMessage `json:"undelivered"`
}

// UndeliveredMessage is one failed held paste (schema 76).
type UndeliveredMessage struct {
	Seq          int64  `json:"seq"`
	Sender       string `json:"sender"`
	Text         string `json:"text"`
	QueuedAtUnix int64  `json:"queued_at_unix"`
	Reason       string `json:"reason"`
}

// ThreadQueueDropRequest is the body of POST /v1/threads/queue/drop (schema 75).
type ThreadQueueDropRequest struct {
	ID  string `json:"id"`
	Seq int64  `json:"seq"`
	// Undelivered (schema 76) drops a failed pane paste instead of a queued turn.
	Undelivered bool `json:"undelivered,omitempty"`
}

// ThreadQueueResendRequest is the body of POST /v1/threads/queue/resend (schema 76):
// deliver a failed pane paste again, through the normal held-delivery path.
type ThreadQueueResendRequest struct {
	ID  string `json:"id"`
	Seq int64  `json:"seq"`
}

// DeleteThreadResponse is the body of POST /v1/threads/delete. SchedulesRemoved
// counts the message schedules that targeted the thread and went with it (schema
// 49) — a schedule whose thread is gone would fire into nothing forever.
type DeleteThreadResponse struct {
	Schema           int    `json:"schema"`
	Deleted          string `json:"deleted"`
	SchedulesRemoved int    `json:"schedules_removed,omitempty"`
}

// ArchiveThreadResponse is the body of POST /v1/threads/archive.
// SchedulesMoved counts the message schedules the archive carried with it
// (schema 54): archiving a thread archives the ACTIVE schedules aimed at it,
// and un-archiving puts exactly those back on the clock. Without it a parked
// thread's schedules went on waking the scheduler to record `skipped:
// archived` at every occurrence, for as long as it stayed parked.
type ArchiveThreadResponse struct {
	Schema         int    `json:"schema"`
	Thread         Thread `json:"thread"`
	SchedulesMoved int    `json:"schedules_moved,omitempty"`
}

// RenameThreadRequest is the body of POST /v1/threads/rename.
type RenameThreadRequest struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// TagThreadRequest is the body of POST /v1/threads/tag: add and/or remove tags.
type TagThreadRequest struct {
	ID     string   `json:"id"`
	Add    []string `json:"add,omitempty"`
	Remove []string `json:"remove,omitempty"`
}

// ArchiveThreadRequest is the body of POST /v1/threads/archive.
type ArchiveThreadRequest struct {
	ID       string `json:"id"`
	Archived bool   `json:"archived"`
	// Force parks a thread that the archive gate would refuse — one still
	// FLAGGED or still RUNNING (schema 57). Archiving is for a finished thread,
	// so the gate protects the two states that mean "not finished": unread
	// output, and a live runtime. Force is for the callers whose whole contract
	// is to archive regardless (a schedule's --on-turn-end policy, `delegate`'s
	// ephemeral worker) and for a user who has decided to park it as it is.
	// Ignored when Archived is false: un-archiving is never gated.
	Force bool `json:"force,omitempty"`
}

// StopThreadRequest is the body of POST /v1/threads/stop (end the runtime —
// agent + tmux session — but KEEP the record, which becomes a dead, resumable
// thread).
type StopThreadRequest struct {
	ID string `json:"id"`
	// Force is required to stop a SHELL thread whose session hosts OTHER
	// threads' agent panes: killing a shell thread kills its whole tmux session,
	// so those agents die with it. An agent thread ignores this (stopping one
	// kills exactly its own pane).
	Force bool `json:"force,omitempty"`
}

// DeleteThreadRequest is the body of POST /v1/threads/delete (drop the record).
// Delete refuses a thread whose runtime is still LIVE unless Force is set —
// deleting a live thread orphans its agent (record gone, process still running).
type DeleteThreadRequest struct {
	ID    string `json:"id"`
	Force bool   `json:"force"`
}

// ThreadResumeRequest is the body of POST /v1/threads/resume (revive a dead
// headed thread). Force is ThreadHeadfulRequest.Force.
type ThreadResumeRequest struct {
	ID    string `json:"id"`
	Force bool   `json:"force,omitempty"`
}

// ThreadHeadfulRequest is the body of POST /v1/threads/headful (promote a live
// headless thread into a headed tmux pane, resuming its conversation).
//
// Force (schema 52) releases a claude BACKGROUND SESSION that owns the thread's
// conversation, by running `claude stop <id>` before reviving — the conversation is
// kept. Without it, a held conversation is a loud 409 naming the holder: stopping a
// background session whose state is "working" interrupts a turn that is running
// right now, so it is never done implicitly.
type ThreadHeadfulRequest struct {
	ID    string `json:"id"`
	Force bool   `json:"force,omitempty"`
}

// ReviveThreadResponse is what POST /v1/threads/{resume,headful} answer (schema 52).
// It is a SUPERSET of ThreadResponse with identical `schema`/`thread` tags, so a
// pre-52 client decoding ThreadResponse is unaffected (the H103 pattern).
//
// ClearedBackgroundSession names the claude background session a Force revive
// stopped, and is empty when none was held. It is what lets a client tell a daemon
// that HONOURED --force from one that predates the flag and ignored it: the latter
// answers with schema < 52, which the client refuses loudly rather than reporting a
// force that never happened.
type ReviveThreadResponse struct {
	Schema                   int    `json:"schema"`
	Thread                   Thread `json:"thread"`
	ClearedBackgroundSession string `json:"cleared_background_session,omitempty"`
}

// PaneLocator is a resolved live pane for a thread.
type PaneLocator struct {
	Session string `json:"session"`
	Window  int    `json:"window"`
	Pane    string `json:"pane"`
	PanePID int    `json:"pane_pid"`
}

// ResolvePaneResponse is returned by GET /v1/threads/{id}/pane. Found is false
// when no live pane bears the thread's marker (the thread is dead).
type ResolvePaneResponse struct {
	Schema int         `json:"schema"`
	Found  bool        `json:"found"`
	Pane   PaneLocator `json:"pane,omitempty"`
}

// ThreadCaptureResponse returns the captured text of a thread's live pane
// (GET /v1/threads/capture?id=&lines=). Lines echoes the request (0 = the visible
// area only; N>0 = the last N lines including scrollback).
type ThreadCaptureResponse struct {
	Schema  int    `json:"schema"`
	ID      string `json:"id"`
	Lines   int    `json:"lines"`
	Content string `json:"content"`
}

// ThreadStatusResponse is the live runtime status of a thread: the two
// orthogonal axes plus the raw signals they derive from.
type ThreadStatusResponse struct {
	Schema       int        `json:"schema"`
	ID           string     `json:"id"`
	Head         Head       `json:"head"`
	Busy         Busy       `json:"busy"`
	Attachment   Attachment `json:"attachment"`
	AgentRunning bool       `json:"agent_running"`
	Clients      int        `json:"clients"`
	Pane         string     `json:"pane,omitempty"`
	// QueuedMessages (schema 75) counts the messages waiting for this headless
	// thread's turn (see ThreadQueueResponse).
	QueuedMessages int `json:"queued_messages,omitempty"`
	// ObservedModel is the model the transcript says the thread last ran on
	// (schema 58; see ThreadSnapshot.ObservedModel).
	ObservedModel string `json:"observed_model,omitempty"`
	// TurnError mirrors Thread.TurnError (schema 64).
	TurnError string `json:"turn_error,omitempty"`
	// Background is the reported in-flight background work (schema 65); nil =
	// not reported. See BackgroundState.
	Background *BackgroundState `json:"background,omitempty"`
}

// NeedsInput is the derived "the human is blocking the agent" view: a live pane
// whose agent is at its prompt (headful·idle), regardless of attachment.
func (s ThreadStatusResponse) NeedsInput() bool { return s.Head == Headful && s.Busy == BusyIdle }

// ThreadRow is a thread plus its live runtime status — the unit the TUI grid
// renders. The status is computed live (never stored).
type ThreadRow struct {
	Thread
	Head       Head       `json:"head"`
	Busy       Busy       `json:"busy"`
	Attachment Attachment `json:"attachment"`
	// TicketsOpen is the number of bound, still-open tickets (not done/dropped)
	// — the TUI's `ticketed` predicate and TICKETS column read it.
	TicketsOpen int `json:"tickets_open"`
	// Schedules / ScheduleNextUnix mirror ThreadSnapshot's (schema 49).
	Schedules        int   `json:"schedules,omitempty"`
	ScheduleNextUnix int64 `json:"schedule_next_unix,omitempty"`
	// TicketName is the newest open ticket's name (the TKT-NAME column); '' if none.
	TicketName string `json:"ticket_name,omitempty"`
	// TicketNeedsInput is true when ANY bound open ticket of this thread needs input
	// (an active ticket on a headful·idle thread) — the TKT-! column.
	TicketNeedsInput bool `json:"ticket_needs_input,omitempty"`
	// CwdRel mirrors ThreadSnapshot.CwdRel: Cwd ~-relative to the OWNING machine's
	// home, so the CWD column / cwd_label rules render correctly cross-machine.
	CwdRel string `json:"cwd_rel,omitempty"`
	// OnHold is the live "on hold right now" flag — OnHoldEffectiveUnix > the OWNING
	// daemon's clock. The owner derives it (only it can compare against its own now).
	// The default view hides on-hold rows; the `on hold` view shows them.
	OnHold bool `json:"on_hold,omitempty"`
	// OnHoldEffectiveUnix is the EFFECTIVE hold deadline: max(this thread's own
	// OnHoldUntilUnix, every same-machine ANCESTOR's own) so a child INHERITS a parent's
	// hold (a held parent parks its whole subtree). Derived per tick by the owner; 0 =
	// not held. OnHoldUntilUnix stays the thread's OWN editable value (what `hold`/`H`
	// set/clear); this is the inherited maximum the view/column read. A thread with a
	// live HoldReleaseUntilUnix takes NO ancestor into this max (schema 48), and the
	// walk from its descendants stops at it, so its subtree is released with it.
	OnHoldEffectiveUnix int64 `json:"on_hold_effective_unix,omitempty"`
	// StateAuthority is which mechanism decided Busy for a headful thread
	// (reported vs heuristic); omitted = unknown/not-applicable. Schema 43.
	// (The blocked/done overlays that briefly lived here in 43 were replaced
	// by the flagged system in 44: agent-stall state is daemon-internal now —
	// it feeds auto-flagging and the wait endpoint's settled condition, both
	// owner-local — and "finished while you weren't looking" became the
	// stored, manually-cleared Flagged field on the record.)
	StateAuthority StateAuthority `json:"state_authority,omitempty"`
	// Background is the reported in-flight background work (schema 65); nil =
	// not reported. See BackgroundState.
	Background *BackgroundState `json:"background,omitempty"`
	// BackgroundBusy is true when the thread reads busy ONLY because of reported
	// background tasks: no turn is in flight (schema 69). The TUI's state gutter
	// draws it as ▷ instead of ▶. Background alone cannot say this: it is carried
	// unchanged through a later turn until that turn ends.
	BackgroundBusy bool `json:"background_busy,omitempty"`
	// ObservedModel mirrors ThreadSnapshot's (schema 58).
	ObservedModel string `json:"observed_model,omitempty"`
	// TurnError mirrors Thread.TurnError (schema 64).
	TurnError string `json:"turn_error,omitempty"`
}

// NeedsInput is the derived needs-input view for a row (headful·idle).
func (r ThreadRow) NeedsInput() bool { return r.Head == Headful && r.Busy == BusyIdle }

// ThreadGridResponse is returned by GET /v1/threads/grid: every thread with its
// live status, optionally fanned out across the mesh.
type ThreadGridResponse struct {
	Schema      int         `json:"schema"`
	Rows        []ThreadRow `json:"rows"`
	Unreachable []string    `json:"unreachable,omitempty"`
}

// ThreadSnapshot is the unit of mesh replication: a thread record plus its live
// state, self-contained so a client renders it with no extra round-trip. Produced
// by the daemon's background state maintainer (never an on-demand probe). See
// _dev/MESH.md.
type ThreadSnapshot struct {
	Thread
	Head       Head       `json:"head"`
	Busy       Busy       `json:"busy"`
	Attachment Attachment `json:"attachment"`
	// AttachedActivityUnix is the newest tmux client_activity (last INPUT from a
	// client, the OWNING machine's clock) among clients attached to the thread's
	// session; 0 = detached or unknown (e.g. a pre-42 peer). Lets a notify hook
	// tell "the user is driving this session" from "a cockpit client is merely
	// parked on it" — raw attachment cannot (schema 42).
	AttachedActivityUnix int64 `json:"attached_activity_unix,omitempty"`
	TicketsOpen          int   `json:"tickets_open"`
	// Schedules / ScheduleNextUnix: how many ENABLED message schedules target
	// this thread and the earliest next fire (schema 49) — owner-stamped, so a
	// TUI on any machine can show "this thread has a heartbeat" without a
	// fan-out. Zero/absent when none.
	Schedules        int    `json:"schedules,omitempty"`
	ScheduleNextUnix int64  `json:"schedule_next_unix,omitempty"`
	TicketName       string `json:"ticket_name,omitempty"`        // newest open ticket's name (TKT-NAME column)
	TicketNeedsInput bool   `json:"ticket_needs_input,omitempty"` // any active ticket on a headful·idle thread
	AgentRunning     bool   `json:"agent_running"`
	LastActiveUnix   int64  `json:"last_active_unix"` // last pane change / turn completion
	// CwdRel is Cwd rendered ~-relative to the OWNING machine's home, stamped by
	// that machine's maintainer (the home is owner data the viewer cannot know). A
	// viewer applies its own [[cwd_label]] rules to this, so the CWD column labels
	// correctly even cross-machine — without it, a viewer with a different home
	// shows the raw absolute path. '' only if the owner's home is unknown.
	CwdRel string `json:"cwd_rel,omitempty"`
	// OnHold is the live "on hold right now" flag (OnHoldEffectiveUnix > the owning
	// daemon's clock), stamped by that machine's maintainer so a cross-machine viewer
	// need not (and cannot reliably) compare against the owner's clock itself.
	OnHold bool `json:"on_hold,omitempty"`
	// OnHoldEffectiveUnix is the effective hold deadline including inherited holds —
	// max(own, same-machine ancestors' own). See ThreadRow.OnHoldEffectiveUnix.
	OnHoldEffectiveUnix int64 `json:"on_hold_effective_unix,omitempty"`
	// StateAuthority is which mechanism decided Busy for this headful thread
	// (reported vs heuristic); omitted = unknown/not-applicable (headless, a
	// pre-43 peer). Stamped by the owning maintainer. Schema 43. (The 43-era
	// blocked/done snapshot overlays were replaced by the stored Flagged
	// record field in 44 — see Thread.Flagged.)
	StateAuthority StateAuthority `json:"state_authority,omitempty"`
	// Background is the reported in-flight background work (schema 65); nil =
	// not reported. See BackgroundState.
	Background *BackgroundState `json:"background,omitempty"`
	// BackgroundBusy is true when the thread reads busy ONLY because of reported
	// background tasks: no turn is in flight (schema 69). The TUI's state gutter
	// draws it as ▷ instead of ▶. Background alone cannot say this: it is carried
	// unchanged through a later turn until that turn ends.
	BackgroundBusy bool `json:"background_busy,omitempty"`
	// ObservedModel is the model the thread's own transcript says it last ran on
	// (schema 58), read by the OWNING daemon from the harness's records — claude
	// assistant entries, codex turn_context, pi model_change/assistant messages —
	// never stored and never guessed. It differs from Thread.Model (the
	// registered model sesh launches with) when the agent was switched in-session
	// or no model was registered. Empty until the conversation has taken a turn,
	// and for a settled archived thread (not observed: its model cannot move).
	ObservedModel string `json:"observed_model,omitempty"`
}

// MachineSnapshot is one machine's live thread state, returned by
// GET /v1/snapshot — a pure read of the maintained state. Normally Threads is the
// FULL set; a schema-41 daemon answering a valid `since=<cursor>` sets Delta and
// sends only the rows changed since that cursor (plus Removed ids), so a mesh
// sync round transfers what changed, not the whole machine.
type MachineSnapshot struct {
	Schema          int              `json:"schema"`
	Machine         string           `json:"machine"`
	GeneratedAtUnix int64            `json:"generated_at_unix"`
	Threads         []ThreadSnapshot `json:"threads"`
	// Delta (schema 41): Threads is the changed-rows set for the requested cursor,
	// not the full machine; Removed lists thread ids deleted since it.
	Delta   bool     `json:"delta,omitempty"`
	Removed []string `json:"removed,omitempty"`
	// Generation (schema 41) is the OPAQUE cursor for the next conditional fetch.
	// Present on every schema-41 response (full or delta); absent from a pre-41
	// daemon, which is how a syncer knows to stay on the ETag/304 flow.
	Generation string `json:"generation,omitempty"`
	// Patches (schema 78) carries the threads that CHANGED since the cursor but
	// that the client already holds, as changed fields only. Sent only on a delta
	// the client asked for with `partial=1`; Threads then holds just the rows the
	// client cannot have (created since the cursor). A thread is in Threads or
	// in Patches, never both; an id deleted and created again since the cursor is
	// in Removed and in Threads.
	Patches []ThreadPatch `json:"patches,omitempty"`
}

// ThreadPatch is the changed part of one ThreadSnapshot (schema 78): the
// top-level JSON fields of the row whose value changed since the client's
// cursor. Set holds each such field that the row now carries, with its new
// value exactly as the full row encodes it; Unset names each such field the row
// no longer carries (an `omitempty` field that returned to its zero value). The
// two lists are what makes "changed to zero" distinct from "not sent": a field
// in neither is unchanged.
//
// A patch only makes sense on top of the row it was computed against. A client
// that does not hold the row must discard its cursor and fetch the full
// snapshot: a row is never built from a patch alone.
type ThreadPatch struct {
	ID    string                     `json:"id"`
	Set   map[string]json.RawMessage `json:"set,omitempty"`
	Unset []string                   `json:"unset,omitempty"`
}

// ApplyThreadPatch returns base with the patch applied, decoded into a fresh
// value (nothing is shared with base). It is the inverse of the owner's field
// diff: applying a delta's patches to the rows the cursor described yields rows
// that encode byte-identically to the owner's current ones.
func ApplyThreadPatch(base ThreadSnapshot, p ThreadPatch) (ThreadSnapshot, error) {
	if p.ID == "" || p.ID != base.ID {
		return ThreadSnapshot{}, fmt.Errorf("thread patch for %q applied to row %q", p.ID, base.ID)
	}
	if _, ok := p.Set["id"]; ok {
		return ThreadSnapshot{}, fmt.Errorf("thread patch for %q sets the id field", p.ID)
	}
	fields, err := ThreadSnapshotFields(base)
	if err != nil {
		return ThreadSnapshot{}, err
	}
	for _, k := range p.Unset {
		if k == "id" {
			return ThreadSnapshot{}, fmt.Errorf("thread patch for %q unsets the id field", p.ID)
		}
		delete(fields, k)
	}
	for k, v := range p.Set {
		fields[k] = v
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return ThreadSnapshot{}, fmt.Errorf("thread patch for %q: %w", p.ID, err)
	}
	var out ThreadSnapshot
	if err := json.Unmarshal(b, &out); err != nil {
		return ThreadSnapshot{}, fmt.Errorf("thread patch for %q: %w", p.ID, err)
	}
	return out, nil
}

// ThreadSnapshotFields returns a row as its top-level JSON fields: the exact
// keys and encoded values the wire carries, which is the granularity a
// ThreadPatch works at.
func ThreadSnapshotFields(th ThreadSnapshot) (map[string]json.RawMessage, error) {
	b, err := json.Marshal(th)
	if err != nil {
		return nil, fmt.Errorf("thread %q: encode: %w", th.ID, err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return nil, fmt.Errorf("thread %q: decode fields: %w", th.ID, err)
	}
	return fields, nil
}

// MachineView is one machine's slice of the merged mesh view: its threads plus how
// fresh they are. Self is always fresh; a peer carries the cache's last-sync time
// and whether the most recent sync attempt reached it (offline → reachable=false,
// last-known threads retained).
type MachineView struct {
	Machine      string           `json:"machine"`
	Self         bool             `json:"self"`
	Reachable    bool             `json:"reachable"`
	SyncedAtUnix int64            `json:"synced_at_unix"`
	Threads      []ThreadSnapshot `json:"threads"`
}

// MeshSnapshot is the merged cross-machine view returned by GET /v1/mesh: this
// machine's live snapshot plus every peer's cached snapshot. Read locally (O(1)),
// offline-capable. See _dev/MESH.md.
type MeshSnapshot struct {
	Schema   int           `json:"schema"`
	Machines []MachineView `json:"machines"`
}

// MeshNudgeRequest (schema 45) is POST /v1/mesh/nudge: sync the named PEER's
// cached snapshot now — a routed write to that machine just succeeded, so the
// local cache is provably stale; refreshing immediately makes the change
// visible in local reads (TUI/mesh) in ~an RTT instead of at the next sync
// cadence tick. Unknown machine or self is a loud 4xx.
type MeshNudgeRequest struct {
	Machine string `json:"machine"`
}

// HeadlessReplyResponse is returned by GET /v1/threads/headless-reply: whether a
// turn is still in flight, and the last completed reply (if any).
type HeadlessReplyResponse struct {
	Schema    int    `json:"schema"`
	ID        string `json:"id"`
	Working   bool   `json:"working"`
	HaveReply bool   `json:"have_reply"`
	Reply     string `json:"reply,omitempty"`
}

// TurnIdentityResponse is returned by GET /v1/threads/turn-identity?pid=N
// (schema 50): the daemon's answer to "is the process with this pid running
// inside a headless turn YOU launched, and if so for which thread?".
//
// It is the identity a daemon-launched worker (a `schedule spawn --headless`
// run, any `thread send-headless` turn) otherwise cannot obtain. Such a process
// has no tmux pane, so before schema 50 the only thing naming its thread was the
// inherited $SESH_THREAD_ID — which `sesh whoami` refuses, correctly, because a
// detached background job carries a perfectly valid id belonging to unrelated
// work. The daemon, however, started the turn and knows exactly which thread it
// is for; the missing half was a way for the worker to PROVE it is that process.
//
// The proof is process ancestry (internal/procs): the daemon remembers the root
// pid of every in-flight turn and walks up from the asking pid. Nothing here is
// inheritable — the only input is a pid and the answer is recomputed from the
// live process tree — so a reparented or detached process (ancestry reaching
// pid 1) is refused exactly as before, and the record disappears when the turn
// ends, so no answer outlives the work it describes.
//
// ID is empty when the process is not inside a live turn, with Reason saying
// which of the possible "no"s it is (nothing in flight, not a descendant, the
// tree could not be read, or — refused rather than guessed — several in-flight
// turns claiming it). Always HTTP 200: "you are not a turn" is an answer, not an
// error. A pre-50 daemon has no such route and 404s, which callers must read as
// "cannot confirm" and refuse on.
type TurnIdentityResponse struct {
	Schema  int    `json:"schema"`
	ID      string `json:"id"`
	Machine string `json:"machine"`
	// TurnPID is the root pid of the matched turn (diagnostic; 0 when none).
	TurnPID int    `json:"turn_pid,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// NotifyThreadRequest toggles a thread's notification gate.
type NotifyThreadRequest struct {
	ID string `json:"id"`
	On bool   `json:"on"`
}

// HoldThreadRequest is the body of POST /v1/threads/hold: park the thread until
// OnHoldUntilUnix (0 = clear the hold). The caller supplies the ABSOLUTE instant
// (the TUI computes "start of tomorrow" for a plain hold, or parses an explicit
// date) — the daemon is a pure setter, mechanism not UX; "on hold right now" is
// derived live from this value vs the owning daemon's clock, so a past instant
// stores cleanly and simply reads as not-on-hold (auto-expiry).
type HoldThreadRequest struct {
	ID              string `json:"id"`
	OnHoldUntilUnix int64  `json:"on_hold_until_unix"`
	// ReleaseUntilUnix is the RELEASE deadline (schema 48): until this instant the
	// thread ignores every ancestor's hold (and its descendants stop inheriting
	// through it). Both fields are written on every call, so the three states are
	// structurally exclusive: hold = {until, 0}, release = {0, until}, clear =
	// {0, 0}. Both non-zero is a LOUD 400 — "held AND released" has no meaning.
	// A pre-48 client omits it, which reads as 0 and so clears any release: the
	// pre-48 semantics of "set a hold" / "clear the hold" are preserved exactly.
	ReleaseUntilUnix int64 `json:"release_until_unix,omitempty"`
}

// HoldThreadResponse is POST /v1/threads/hold's reply (schema 48): a superset of
// ThreadResponse — same `schema`/`thread` tags, so a pre-48 client decoding into
// ThreadResponse is unaffected — plus what the caller CANNOT derive for itself.
// Inheritance is resolved owner-side over that machine's whole record set, so
// without this a CLI clearing a child's hold had no way to know the thread was
// still parked by an ancestor, and printed "hold cleared" while nothing changed.
type HoldThreadResponse struct {
	Schema int    `json:"schema"`
	Thread Thread `json:"thread"`
	// OnHoldEffectiveUnix is the thread's effective hold deadline AFTER this write
	// (max over the chain, or its own alone when released); 0 = not held.
	OnHoldEffectiveUnix int64 `json:"on_hold_effective_unix,omitempty"`
	// HeldByID/HeldByName name the ANCESTOR whose hold dominates after this write —
	// set only when the thread is held by something other than its own deadline, i.e.
	// exactly when a caller's "clear" did not actually unhold it. '' otherwise.
	HeldByID   string `json:"held_by_id,omitempty"`
	HeldByName string `json:"held_by_name,omitempty"`
}

// FlagThreadRequest is POST /v1/threads/flag (schema 44). Action semantics:
//   - "on":      flag the thread (manual). Also RE-ENABLES flagging if it was
//     disabled — one simple rule instead of an auto-vs-manual provenance bit.
//   - "off":     clear the flag (+ its reason). Flags NEVER auto-clear.
//   - "disable": suppress auto-flagging for this thread (parent-monitored
//     children); also clears any current flag.
//   - "enable":  re-allow auto-flagging (does not flag by itself).
type FlagThreadRequest struct {
	ID     string `json:"id"`
	Action string `json:"action"`
}

// FlagThreadRequest actions.
const (
	FlagOn      = "on"
	FlagOff     = "off"
	FlagDisable = "disable"
	FlagEnable  = "enable"
)

// ThreadWaitResponse is GET /v1/threads/wait?id=&until=&timeout_ms= — one
// server-owned bounded wait for a thread state (schema 43). The daemon polls
// its maintained state internally (~100ms) for up to timeout_ms (capped at
// 10s per request — clients loop to their own deadline, which keeps every
// transport's per-request timeout safe). reached=false after the bound is a
// normal outcome (200), not an error: the caller's loop decides when the
// OVERALL wait has failed. `until` vocabulary: busy | idle | blocked |
// settled (= idle or blocked — "the agent stopped running on its own").
type ThreadWaitResponse struct {
	Schema  int    `json:"schema"`
	ID      string `json:"id"`
	Reached bool   `json:"reached"`
	Head    Head   `json:"head"`
	Busy    Busy   `json:"busy"`
	Blocked bool   `json:"blocked,omitempty"`
	// LastActiveUnix rides along for the send --wait stall guard: delivered
	// keystrokes change the pane, which bumps it even before a turn latches.
	LastActiveUnix int64 `json:"last_active_unix,omitempty"`
	// TurnError mirrors Thread.TurnError (schema 64).
	TurnError string `json:"turn_error,omitempty"`
}

// ReportStateRequest is POST /v1/threads/report-state — an in-agent reporter
// (a pi extension, a claude hook) tells the OWNING daemon a turn-lifecycle
// fact about its thread (schema 43; see _dev/STATE_AUTHORITY.md). Seq must
// be strictly increasing per thread: a stale/duplicate seq is refused loudly
// (409), never applied out of order — reports may race over the wire and a
// late-arriving turn_started must not overwrite the turn_ended after it.
type ReportStateRequest struct {
	ThreadID string `json:"thread_id"`
	// Source identifies the reporter (e.g. "sesh:pi-ext"), for diagnostics.
	Source string `json:"source"`
	// Event is one of the Report* constants below.
	Event string `json:"event"`
	Seq   int64  `json:"seq"`
	// Reason optionally describes a `blocked` event (e.g. the permission
	// prompt's message). Ignored for other events.
	Reason string `json:"reason,omitempty"`
	// AgentSessionID is the agent's OWN conversation id, when the reporter
	// knows it (schema 46: codex's notify payload carries it as "thread-id").
	// The daemon stamps it onto the thread record — the authoritative capture
	// for codex, whose id is minted on the first turn and was otherwise only
	// recovered by ambiguous cwd+time rollout discovery at revive time.
	AgentSessionID string `json:"agent_session_id,omitempty"`
	// Background is the agent's in-flight background work at a turn_ended
	// (schema 65; claude's Stop hook). nil = the reporter did not say, which
	// the daemon records as not reported, never as nothing running. Refused
	// on any other event: background state is only known at a turn end.
	Background *BackgroundState `json:"background,omitempty"`
}

// Reporter event vocabulary. `release` withdraws the reporter's authority
// (only a real agent QUIT should send it — see the pi runtime-rebind footnote
// in _dev/STATE_AUTHORITY.md); the thread then degrades to the heuristic floor.
// `blocked`/`unblocked` overlay the busy axis: the agent is MID-TURN but
// stalled on the human (an approval prompt, a question). turn_started and
// turn_ended both clear the blocked overlay — a new or finished turn is never
// still blocked. Since 44 the blocked state is DAEMON-INTERNAL (no snapshot
// field): it feeds the auto-flag trigger and the wait endpoint's
// blocked/settled conditions, both resolved on the owning daemon.
const (
	ReportTurnStarted = "turn_started"
	ReportTurnEnded   = "turn_ended"
	// ReportTurnEndedNoAuthority: a turn-end signal from a reporter that
	// CANNOT report turn starts (codex's notify hook). It feeds the auto-flag
	// decision but claims NO busy authority — a one-directional authority
	// would pin idle through real turns, the very reason codex is a justified
	// N/A on thread.state-authority (schema 44).
	ReportTurnEndedNoAuthority = "turn_ended_no_authority"
	ReportBlocked              = "blocked"
	ReportUnblocked            = "unblocked"
	ReportRelease              = "release"
)

// AdoptThreadRequest brings an agent sesh didn't spawn under management.
//
// Two modes:
//   - PANE adopt (Pane set): a live agent running on the work server is brought
//     under management; detection is per agent, every ambiguity loud.
//   - HEADLESS adopt (Pane empty): an EXISTING conversation that is NOT running
//     anywhere (e.g. a claude transcript on disk) is registered as a durable
//     headless thread. There is no pane to inspect, so SessionID and AgentKind
//     must be supplied explicitly; the caller asserts both.
type AdoptThreadRequest struct {
	Pane string `json:"pane"`
	Name string `json:"name"`
	// SessionID, when set, is the agent's conversation id supplied EXPLICITLY by the
	// caller. In PANE adopt it's used when auto-detection can't find it (e.g. claude
	// launched with a bare `-r`, no id in argv) and bypasses per-agent detection (the
	// pane must still hold a live agent). In HEADLESS adopt it is REQUIRED — it is the
	// existing conversation the headless thread binds to.
	SessionID string `json:"session_id,omitempty"`
	// AgentKind (claude|codex|pi) is REQUIRED for HEADLESS adopt (no pane to detect
	// it) and must be empty for PANE adopt (the live pane's agent is authoritative).
	AgentKind string `json:"agent_kind,omitempty"`
	// Cwd is the headless thread's working directory (HEADLESS adopt only). The
	// owning daemon expands a leading ~ against its own home.
	Cwd string `json:"cwd,omitempty"`
}

// MetaThreadRequest sets (” value = deletes) one meta key.
type MetaThreadRequest struct {
	ID    string `json:"id"`
	Key   string `json:"key"`
	Value string `json:"value"`
}
