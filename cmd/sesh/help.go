package main

// CLI help (G6). The dispatch in main.go is hand-rolled (no flag library), so help
// is a central registry keyed by command path ("thread", "thread new", "tmux nav",
// …). `-h`/`--help` at any level, and `sesh help [cmd [sub]]`, resolve a path and
// print that node's summary, usage (with every flag), subcommands, and examples — so
// an agent can learn the whole tool from --help alone. The registry is the single
// source of help truth; a meta-test (help_test.go) fails if a dispatched command has
// no entry, so help can't silently drift behind the CLI surface.

import (
	"fmt"
	"sort"
	"strings"

	"github.com/lukastk/sesh/internal/tui"
)

type cmdHelp struct {
	summary  string
	usage    string
	long     string
	examples []string
}

// helpRegistry: command path → help. Top-level commands have a single-word key;
// subcommands use "<parent> <sub>".
var helpRegistry = map[string]cmdHelp{
	"daemon": {
		summary:  "per-machine daemon lifecycle (run | start | stop | restart | status)",
		usage:    "sesh daemon <run|start|stop|restart|status>",
		examples: []string{"sesh daemon start", "sesh daemon status --json"},
	},
	"daemon run": {
		summary:  "run the daemon in the foreground (the server loop that `start` spawns detached; used directly by tests)",
		usage:    "sesh daemon run",
		examples: []string{"sesh daemon run"},
	},
	"daemon start": {
		summary:  "spawn the daemon detached and wait until it answers health",
		usage:    "sesh daemon start",
		examples: []string{"sesh daemon start"},
	},
	"daemon stop": {
		summary:  "ask the running daemon to shut down and wait until its socket is gone",
		usage:    "sesh daemon stop",
		examples: []string{"sesh daemon stop"},
	},
	"daemon restart": {
		summary:  "stop then start the daemon (a not-running daemon is a legitimate restart precondition)",
		usage:    "sesh daemon restart",
		examples: []string{"sesh daemon restart"},
	},
	"daemon status": {
		summary:  "print the running daemon's status (machine, pid, version, uptime, db, socket, schema)",
		usage:    "sesh daemon status [--json]",
		examples: []string{"sesh daemon status", "sesh daemon status --json"},
	},

	"tmux": {
		summary:  "tmux orchestration layer (current | info | create-session | kill-session | create-pane | send-text | stage-file | nav | master-current)",
		usage:    "sesh tmux <current|info|create-session|kill-session|create-pane|send-text|stage-file|nav|master-current>",
		examples: []string{"sesh tmux current --json", "sesh tmux nav --to macbook:sesh_fix-bug"},
	},
	"tmux current": {
		summary:  "print the thread/session/pane the caller's own $TMUX pane is in (client-side; needs the caller's $TMUX)",
		usage:    "sesh tmux current [--json]",
		examples: []string{"sesh tmux current", "sesh tmux current --json"},
	},
	"tmux info": {
		summary:  "list the work server's tmux sessions as JSONL (one per line); routes cross-machine",
		usage:    "sesh tmux info [--session <name>] [--machine <m>]",
		examples: []string{"sesh tmux info", "sesh tmux info --machine macbook"},
	},
	"tmux create-session": {
		summary:  "create a tmux session on the work server with an optional start dir and env",
		usage:    "sesh tmux create-session --name <name> [--dir <dir>] [--env <KEY=VALUE>]... [--machine <m>]",
		examples: []string{"sesh tmux create-session --name scratch --dir ~/proj", "sesh tmux create-session --name w --env FOO=bar --env BAZ=qux"},
	},
	"tmux kill-session": {
		summary:  "kill one session (by exact name) on the work server; routes cross-machine. A non-existent session is a loud error",
		usage:    "sesh tmux kill-session --target <name> [--machine <m>]",
		examples: []string{"sesh tmux kill-session --target scratch", "sesh tmux kill-session --target sesh_old --machine macbook"},
	},
	"tmux create-pane": {
		summary:  "split a tmux target into a new pane with an optional start dir",
		usage:    "sesh tmux create-pane --target <session/window/pane> [--dir <dir>] [--machine <m>]",
		examples: []string{"sesh tmux create-pane --target scratch --dir ~/proj"},
	},
	"tmux send-text": {
		summary:  "send literal text (optionally with a trailing Enter) to a tmux target pane",
		usage:    "sesh tmux send-text --target <pane> --text <text> [--enter] [--machine <m>]",
		examples: []string{"sesh tmux send-text --target sesh_x:0.0 --text 'echo hi' --enter"},
	},
	"tmux stage-file": {
		summary:  "stage a local file's bytes onto a machine (pipes bytes over ssh for a remote target); prints the staged path. Carve-out: stays on ssh transport",
		usage:    "sesh tmux stage-file --to <machine> [--stdin --name <name>] [<localpath>] [--machine <m>]",
		examples: []string{"sesh tmux stage-file --to macbook ./screenshot.png", "cat f | sesh tmux stage-file --to mymain --stdin --name f"},
	},
	"tmux nav": {
		summary:  "navigate to a thread's session+window: switch the master's outer+inner clients, or the current client (--in-client), or attach this terminal (--attach). --thread lands on the thread's window; --last toggles to the previous sesh-nav location (the prefix+L 'last window'); --cycle-flagged next|prev steps the cockpit through the FLAGGED threads of the active view in the TUI's own order (master prefix+, / prefix+.), resolving where the cockpit is ONCE — as both the start point and the prefix+L from-location. Carve-out: stays on ssh transport",
		usage:    "sesh tmux nav (--to <machine>:<session> [--thread <id>] | --last | --cycle-flagged <next|prev> [--dry-run]) [--in-client [--client <client>]] [--attach] [--machine <m>]",
		examples: []string{"sesh tmux nav --to mymain:sesh_fix-bug", "sesh tmux nav --to mymain:sesh_x --in-client", "sesh tmux nav --last", "SESH_NAV_CLIENT=/dev/pts/3 sesh tmux nav --cycle-flagged next", "sesh tmux nav --cycle-flagged prev --dry-run"},
	},
	"tmux master-current": {
		summary:  "print the thread id (or --session name, or --json {thread_id,session,window}) the origin master's window currently shows on this work server; routes cross-machine",
		usage:    "sesh tmux master-current --origin <machine> [--session|--json] [--machine <m>]",
		examples: []string{"sesh tmux master-current --origin mymain", "sesh tmux master-current --origin mymain --json --machine macbook"},
	},

	"shell": {
		summary:  "shell threads — a tracked tmux SESSION as a first-class thread (new | enter | here | promote | sessions | info | panes)",
		usage:    "sesh shell <new|enter|here|promote|sessions|info|panes> [flags]",
		examples: []string{"sesh shell enter --cwd ~/dev/20260214_0opf84__appgarden", "sesh shell here", "sesh shell sessions"},
		long: `A SHELL THREAD is a tracked tmux session. Its durable content is its working
directory, the way an agent thread's is its conversation: headful means a live
session exists, headless means it is a remembered place, and reviving it
(sesh thread resume) recreates the session in that directory.

Everything a shell thread shares with an agent thread is the ordinary
` + "`sesh thread`" + ` surface, unchanged: list, rename, tag, pin, hold, archive,
delete, reparent, meta, notify, flag, resume, stop and send. Only the verbs
here are shell-specific.

It has NO conversation, so fork / transcript / send-headless / --model refuse
loudly. Use ` + "`sesh shell info --json`" + ` to get everything needed to drive the
session with raw tmux — sesh deliberately does not reimplement tmux.`,
	},
	"shell new": {
		summary:  "record a tracked tmux session in a directory and start it",
		usage:    "sesh shell new --cwd <dir> [--name <n>] [--session-name <s>] [--parent <id>] [--no-start] [--json] [--machine <m>]",
		examples: []string{"sesh shell new --cwd ~/dev/appgarden", "sesh shell new --cwd ~/src --name tests --machine macbook"},
		long: `Refuses when a non-archived shell thread with the derived name already exists in
that cwd: several shells in one directory are fine, but they need distinct names
or their rows are indistinguishable. Pass --name, or use ` + "`shell enter`" + ` to
enter the existing one. --no-start records the place without starting a session
(born headless).`,
	},
	"shell enter": {
		summary:  "enter the shell thread for a directory, creating it if there is none (idempotent)",
		usage:    "sesh shell enter --cwd <dir> [--name <n>] [--session-name <s>] [--parent <id>] [--json] [--machine <m>]",
		examples: []string{"sesh shell enter --cwd ~/dev/20260214_0opf84__appgarden"},
		long: `The box flow. Keyed on (cwd, name) among non-archived shell threads on the target
machine: an existing one is returned (and its session restarted if it had gone
away), otherwise one is created. Never makes a duplicate.`,
	},
	"shell here": {
		summary:  "promote the tmux session you are currently in into a tracked shell thread",
		usage:    "sesh shell here [--name <n>] [--parent <id>] [--json]",
		examples: []string{"sesh shell here", "sesh shell here --name appgarden"},
		long: `Resolves the CALLER's session from $TMUX/$TMUX_PANE, so it is deliberately not
--machine-routable: the session it means is the one you are sitting in. Work
server only. Refuses loudly if that session is already a shell thread.`,
	},
	"shell promote": {
		summary:  "promote a named untracked tmux session into a tracked shell thread",
		usage:    "sesh shell promote --session <name> [--name <n>] [--parent <id>] [--json] [--machine <m>]",
		examples: []string{"sesh shell promote --session scratch", "sesh shell promote --session build --machine macbook"},
		long: `The thread's cwd is taken from the session's START directory (tmux
#{session_path}), which does not drift when a pane cds away. If tmux does not
report one, the active pane's path is used and that fallback is logged, because
it CAN be wrong.`,
	},
	"shell sessions": {
		summary:  "list every live tmux session on the work server, classified (shell | agent | ghost | stale)",
		usage:    "sesh shell sessions [--json] [--machine <m>]",
		examples: []string{"sesh shell sessions", "sesh shell sessions --json --machine macbook"},
		long: `shell = tracked (carries a marker resolving to a record); agent = hosts agent
thread panes; ghost = no sesh identity at all, the promote target; stale = a
marker whose record is gone (a delete that failed to unstamp — promotable, but a
bug worth seeing). Sessions are enumerated live and never recorded.`,
	},
	"shell info": {
		summary:  "a shell thread's locator + live window/pane tree, incl. the raw-tmux prefix",
		usage:    "sesh shell info --id <id> [--json] [--machine <m>]",
		examples: []string{"sesh shell info --id 4d4e", "sesh shell info --id 4d4e --json"},
		long: `--json returns the socket path and a ready-to-paste tmux_prefix so anything sesh
does not wrap can be driven straight against the tmux server.`,
	},
	"shell panes": {
		summary:  "flat list of the panes in a shell thread's session (pane, command, pid, cwd, owning thread)",
		usage:    "sesh shell panes --id <id> [--json] [--machine <m>]",
		examples: []string{"sesh shell panes --id 4d4e"},
	},

	"thread": {
		summary:  "thread layer — coding-agent sessions (new | list | stop | delete | resume | headful | rename | tag | archive | send | send-headless | queue | find | status | grid | …)",
		usage:    "sesh thread <new|list|stop|pane|capture|status|send|send-headless|queue|find|headless-reply|rename|info|adopt|transcript|notify|mcp-arg|reparent|tag|archive|delete|resume|headful|grid|snapshot>",
		examples: []string{"sesh thread new --agent claude --name fix-bug --cwd ~/proj", "sesh thread list --all-machines"},
	},
	"thread new": {
		summary:  "spawn a new headed thread (agent in a real tmux pane) or a headless thread (--headless); supports forking and parent inference. --fork-from branches an existing conversation into a HEADLESS thread (the branched transcript exists, so its next turn resumes it; nothing is spawned, so --msg, placement and --yolo/--sandbox are refused — promote it with `thread headful` or run its first turn with `thread send-headless`). --agent overrides [defaults] agent; when both are absent creation refuses loudly (forks inherit the source agent). --cwd accepts a relative path (expanded against the invocation directory) or ~/… (resolved by the OWNING daemon against THAT machine's home, so a ~-relative cwd is portable across a --machine spawn) and defaults to the current dir '.'. --model pins an opaque agent model on the thread (applied on spawn, resume, and every headless turn; empty = the agent's default; a bad model fails loudly at the agent). --mcp-arg <server>=<arg> (repeatable) adds an argument to a global MCP server entry for this thread alone, applied at every start; a fork inherits none, so give a fork its own. Placement (a session may host many threads): --into-session adds a window to an existing session, --into-window splits a target into a new pane, --into-pane runs the agent in an EXISTING shell pane (register-then-exec; pair with --exec). --virtual creates a VIRTUAL thread instead: a pure grouping node with NO agent (parent other threads under it; renders ≡ in the TUI) — takes no agent-shaped flag, cwd is optional (kept as the default for a later `thread realize`), and agent verbs on it refuse loudly until realized.",
		usage:    "sesh thread new [--agent <claude|codex|pi|mypi>] [--cwd <dir>] [--name <name>] [--model <m>] [--mcp-arg <server>=<arg>]... [--headless] [--virtual] [--divider] [--parent <id>] [--no-parent] [--parent-shell] [--fork-from <id>] [--message-id <n>] [--yolo|--sandbox] [--msg <text>] [--into-session <name>|--into-window <target>|--into-pane <pane> [--exec]] [--env KEY=VALUE]... [--env-file <path>] [--no-inherit-env] [--machine <m>] [--json]",
		examples: []string{"sesh thread new --name default-agent --cwd ~/proj", "sesh thread new --agent claude --name fix-bug --cwd ~/proj", "sesh thread new --agent pi --name notes --cwd . --headless", "sesh thread new --agent pi --name fast --cwd . --headless --model anthropic/claude-haiku-4-5", "exec sesh thread new --agent claude --name here --into-pane $TMUX_PANE --exec", "sesh thread new --virtual --name 'project X'", "sesh thread new --divider --name 'today'"},
	},
	"thread mcp-arg": {
		summary:  "the arguments a thread adds to global MCP server entries (set | unset | list). The owning daemon applies them at spawn, resume, a restart in place and every headless turn: they are appended to the global entry's own arguments, for this thread's processes only. For paths and switches, never secrets: they are stored on the thread record and replicate to peers. A running agent keeps what it started with; a fork inherits none",
		usage:    "sesh thread mcp-arg <set|unset|list> [--id <id>] [--machine <m>]",
		examples: []string{"sesh thread mcp-arg list --id 1a2b", "sesh thread mcp-arg set --id 1a2b --mcp-arg soliton=--agent-file=/home/me/agent.json"},
	},
	"thread mcp-arg set": {
		summary:  "replace the thread's arguments for each named server; other servers are kept. Repeat --mcp-arg to give a server several, in order. Takes effect at the thread's next start, and the agent running now keeps what it started with. Refuses a thread on a daemon that predates MCP arguments",
		usage:    "sesh thread mcp-arg set --mcp-arg <server>=<arg>... [--id <id>] [--machine <m>] [--json]",
		examples: []string{"sesh thread mcp-arg set --id 1a2b --mcp-arg soliton=--agent-file=/home/me/agent.json"},
	},
	"thread mcp-arg unset": {
		summary:  "remove all of the thread's arguments for each named server; a server that has none is an error. Takes effect at the thread's next start",
		usage:    "sesh thread mcp-arg unset --server <server>... [--id <id>] [--machine <m>] [--json]",
		examples: []string{"sesh thread mcp-arg unset --id 1a2b --server soliton"},
	},
	"thread mcp-arg list": {
		summary:  "print the thread's arguments, one <server>=<arg> per line in the order they are applied (the form `set` takes); nothing for a thread that has none. --json gives {schema, id, mcp_args}",
		usage:    "sesh thread mcp-arg list [--id <id>] [--machine <m>] [--json]",
		examples: []string{"sesh thread mcp-arg list --id 1a2b --json"},
	},
	"thread list": {
		summary:  "list threads (id, agent, name, session, cwd); optionally archived and/or fanned out across the mesh",
		usage:    "sesh thread list [--archived] [--all-machines] [--machine <m>] [--json]",
		examples: []string{"sesh thread list", "sesh thread list --all-machines --json"},
	},
	"thread stop": {
		summary:  "end a thread's runtime (agent + tmux session) but keep the record, making it a dead, resumable thread",
		usage:    "sesh thread stop --id <id> [--force] [--machine <m>]",
		examples: []string{"sesh thread stop --id 1a2b3c4d"},
	},
	"thread pane": {
		summary:  "print a thread's live tmux pane locator (session:window pane, pid); errors if dead",
		usage:    "sesh thread pane --id <id> [--machine <m>] [--json]",
		examples: []string{"sesh thread pane --id 1a2b3c4d"},
	},
	"thread capture": {
		summary:  "print the live text of a thread's tmux pane (supervise a possibly-stalled child agent); routed cross-machine",
		usage:    "sesh thread capture [--id <id>] [--lines <n>] [--machine <m>] [--json]",
		examples: []string{"sesh thread capture --id 1a2b3c4d --lines 80"},
	},
	"thread status": {
		summary:  "print a thread's two state axes (head, busy), attachment, agent-running, needs-input, and pane",
		usage:    "sesh thread status --id <id> [--machine <m>] [--json]",
		examples: []string{"sesh thread status --id 1a2b3c4d --json"},
	},
	"thread send": {
		summary: "send to a thread: a live headed Pi conversation takes RPC steering without touching the editor; other headed agents get a guarded terminal paste; a headless thread takes the message as a turn (queued behind a turn in flight)",
		long: `Pi text is LITERAL, including a leading slash: use thread command for commands.
Pi RPC acknowledgement means submitted, not model completion. Missing/broken RPC
fails loudly; no terminal fallback and no automatic retry. Pi bypasses typing guards.
For other agents the daemon holds the paste until [send] respect_typing (60s) of
viewer quiet, or fails and flags at the deadline (10m). --wait waits for the turn.
A HEADLESS thread (no live pane) takes the message as a turn: an idle thread starts it
at once; a thread whose turn is in flight QUEUES it (on_typing defer or wait), and the
queue runs each message as the next turn, in send order, when the turn ends. --on-typing
skip refuses instead of queueing. A queued message is never dropped silently: if its
delivery cannot start, the thread is flagged with it and it stays queued (see
` + "`thread queue`" + `). --wait then waits for that message's turn to settle.`,
		usage:    "sesh thread send --id <id> --text <text> [--pane <%id>] [--window <n>] [--wait --timeout <dur>] [--respect-typing <dur>] [--typing-deadline <dur>] [--on-typing <defer|wait|skip>] [--machine <m>]",
		examples: []string{"sesh thread send --id 1a2b3c4d --text 'run the tests'", "sesh thread send --id 1a2b3c4d --text 'fix it' --wait --timeout 5m", "sesh thread send --id 1a2b3c4d --text 'now' --respect-typing 0"},
	},
	"thread find": {
		summary:  "find a thread by id or id prefix on ANY machine the mesh knows: prints each match with the machine that owns it. Read from the local daemon's mesh cache, so it costs no network hop.",
		usage:    "sesh thread find <id-or-prefix> [--json]",
		examples: []string{"sesh thread find 8e529ef4", "sesh thread find 1fb199f6 --json"},
	},
	"thread queue": {
		summary:  "list a thread's queued messages (headless: sent while a turn was in flight, in the order they will run) and UNDELIVERED pane messages (text kept after a held paste failed); drop one without delivering it, or resend an undelivered one",
		usage:    "sesh thread queue --id <id> [--drop <seq> | --resend <seq> | --drop-undelivered <seq>] [--json] [--machine <m>]",
		examples: []string{"sesh thread queue --id 1a2b3c4d", "sesh thread queue --id 1a2b3c4d --drop 3", "sesh thread queue --id 1a2b3c4d --resend 4"},
	},
	"thread command": {
		summary:  "explicitly invoke a command in a live Pi session (never terminal paste)",
		usage:    "sesh thread command [--id <id>] [--text </command> | --request-id <uuid>] --timeout <dur> [--json] [--machine <m>]",
		examples: []string{"sesh thread command --id 1a2b3c4d --text '/compact retain the plan' --timeout 5m"},
		long: `Requires pi-rpc-socket protocol 2 (update then /reload in Pi).
Supported native commands: /compact [instructions], /model <pattern>, /thinking
[level], /name [name], /session. Compaction reports real completion or failure.
Registered extension commands, templates and skills can be dispatched, but return
submitted: Pi’s public API cannot report their async completion/errors to the caller.
Identity-changing commands, reload, auth and UI pickers are not supported.
A request UUID is printed before sending. After timeout/lost response, poll with
--request-id rather than sending again: the operation may still be running.
Operations expire an hour after completion and are lost on reload/exit.`,
	},
	"thread wait": {
		summary:  "block until a thread reaches a state (server-owned wait; one routed hop for --machine)",
		usage:    "sesh thread wait --until <busy|idle|blocked|settled> --timeout <dur> [--id <id>] [--machine <m>]",
		examples: []string{"sesh thread wait --id 1a2b3c4d --until settled --timeout 5m", "sesh thread wait --id 1a2b3c4d --until blocked --timeout 2m"},
	},
	"thread send-headless": {
		summary:  "start a headless turn on an idle thread (a stateless --resume turn); 409 if a pane is live or a turn is in flight (strict: it never queues — `thread send` queues behind a turn in flight). --model overrides the thread's pinned model for THIS turn only (empty = the thread's model / agent default).",
		usage:    "sesh thread send-headless --id <id> --text <text> [--model <m>] [--machine <m>]",
		examples: []string{"sesh thread send-headless --id 1a2b3c4d --text 'summarize the diff'", "sesh thread send-headless --id 1a2b3c4d --text 'quick check' --model anthropic/claude-haiku-4-5"},
	},
	"thread headless-reply": {
		summary:  "poll for a headless turn's completion and print whether it's working and its reply",
		usage:    "sesh thread headless-reply --id <id> [--machine <m>] [--json]",
		examples: []string{"sesh thread headless-reply --id 1a2b3c4d --json"},
	},
	"thread rename": {
		summary:  "rename a thread (pass --name '' to clear the name — a nameless thread, or a bare-rule divider)",
		usage:    "sesh thread rename --id <id> --name <name> [--machine <m>]",
		examples: []string{"sesh thread rename --id 1a2b3c4d --name better-name", "sesh thread rename --id 1a2b3c4d --name ''"},
	},
	"thread info": {
		summary:  "describe one thread: record, both state axes, attachment, tmux locator, and tickets (alias of `sesh info`)",
		usage:    "sesh thread info [--id <id>] [--machine <m>] [--json]",
		examples: []string{"sesh thread info --id 1a2b3c4d"},
	},
	"thread whoami": {
		summary:  "print the current thread's uuid only when the identity is VERIFIED, else exit non-zero (alias of `sesh whoami`)",
		usage:    "sesh thread whoami [--json] [--allow-unverified]",
		examples: []string{"sesh thread whoami", "TID=$(sesh thread whoami) || exit 1"},
	},
	"thread adopt": {
		summary:  "bring an agent under sesh management. PANE adopt (default): a live work-server pane; --session-id supplies the conversation id when it can't be auto-detected (e.g. a claude launched with a bare -r). HEADLESS adopt (--agent): register an EXISTING, not-running conversation (--session-id) as a durable headless thread — no pane is used.",
		usage:    "sesh thread adopt --name <name> [--pane <pane>] [--session-id <uuid>] [--agent <claude|codex|pi|mypi>] [--cwd <dir>] [--machine <m>] [--json]",
		examples: []string{"sesh thread adopt --name adopted-claude --pane %42", "sesh thread adopt --name here", "sesh thread adopt --name here --session-id 9b8fccb0-e57a-484c-9c3d-353489f26d67", "sesh thread adopt --name corkboard --agent claude --session-id c79b8f02-2fed-4f5f-8fc9-293bd56caf6e --cwd ~/dev/corkboard"},
	},
	"thread transcript": {
		summary:  "print a thread conversation's raw transcript lines (owner-side read; current thread inferred when no id)",
		usage:    "sesh thread transcript [--id <id>] [--tail <n>] [--machine <m>] [--json]",
		examples: []string{"sesh thread transcript --id 1a2b3c4d --tail 50"},
	},
	"thread notify": {
		summary:  "toggle a thread's notification gate on or off",
		usage:    "sesh thread notify (--on|--off) [--id <id>] [--machine <m>]",
		examples: []string{"sesh thread notify --on --id 1a2b3c4d", "sesh thread notify --off"},
	},
	"thread set-model": {
		summary:  "change a thread's REGISTERED model (what spawn, resume and every headless turn launch it with); a live agent keeps its current model — use switch-model for that",
		usage:    "sesh thread set-model (--model <m>|--clear) [--id <id>] [--json] [--machine <m>]",
		examples: []string{"sesh thread set-model --model opus --id 1a2b3c4d", "sesh thread set-model --clear"},
	},
	"thread switch-model": {
		summary:  "change the registered model AND the live agent's, session-only: claude's pane restarts in place on the new model (the conversation resumes; the process and any turn in flight do not), codex gets `/model <m>`, pi/mypi switch over pi-rpc-socket; no live agent = record only. Refuses a mid-turn thread without --force",
		usage:    "sesh thread switch-model --id <id> --model <m> [--force] [--json] [--machine <m>]",
		examples: []string{"sesh thread switch-model --id 1a2b3c4d --model sonnet", "sesh thread switch-model --id 1a2b --model openai-codex/gpt-6-astra --machine macstudio"},
	},
	"thread restart": {
		summary:  "replace a thread's running agent with a new process on the same conversation, in the same pane: what applies environment changes to the agent process itself and its MCP servers. Refuses a thread that is mid-turn without --force",
		usage:    "sesh thread restart --id <id> [--force] [--json] [--machine <m>]",
		examples: []string{"sesh thread restart --id 1a2b3c4d"},
	},
	"thread hold": {
		summary: "park a thread until a date (hidden from the default active view), release it from an ancestor's hold, or clear both",
		usage:   "sesh thread hold (--until <YYYY-MM-DD>|--until-unix <n>|--release|--clear) [--id <id>] [--machine <m>]",
		examples: []string{
			"sesh thread hold --until 2026-07-01 --id 1a2b3c4d",
			"sesh thread hold --release --id 1a2b3c4d",
			"sesh thread hold --clear",
		},
	},
	"thread flag": {
		summary:  "flag/unflag a thread (needs-attention marker) or disable/enable its auto-flagging",
		usage:    "sesh thread flag (--on|--off|--disable|--enable) [--id <id>] [--machine <m>]",
		examples: []string{"sesh thread flag --off --id 1a2b3c4d", "sesh thread flag --disable --id 1a2b3c4d"},
	},
	"thread report-state": {
		summary:  "report an in-agent turn-lifecycle fact (reporter hooks; overrides the busy heuristic)",
		usage:    "sesh thread report-state --event <turn_started|turn_ended|blocked|unblocked|release> --source <s> [--id <id>] [--seq <n>] [--reason <text>] [--agent-session <id>] [--background-json <json>] [--machine <m>]",
		examples: []string{"sesh thread report-state --event turn_ended --source sesh:pi-ext", `sesh thread report-state --event turn_ended --source sesh:claude-hook --background-json '{"tasks":[{"id":"b1","type":"shell","description":"npm run dev"}],"wakeups":[]}'`},
	},
	"thread reparent": {
		summary:  "re-parent a thread to a new parent, or make it a root (--root)",
		usage:    "sesh thread reparent (--parent <id>|--root) [--id <id>] [--machine <m>]",
		examples: []string{"sesh thread reparent --id 1a2b3c4d --parent 9f8e7d6c", "sesh thread reparent --id 1a2b3c4d --root"},
	},
	"thread pin": {
		summary:  "pin a top-level thread (or divider) into the MANUAL ORDER — pinned threads render as a block ABOVE the auto-sorted list, ordered by a fractional key. Placement is at most one of --top (default) / --bottom / --before <id> / --after <id> / --order <f>; the fractional key is computed client-side from the merged cross-machine block. Only a parentless thread can be pinned; the same command REPOSITIONS an already-pinned thread or divider. Pinning is cleared when a thread is archived or reparented under another thread.",
		usage:    "sesh thread pin [--id <id>] [--top|--bottom|--before <id>|--after <id>|--order <f>] [--machine <m>]",
		examples: []string{"sesh thread pin --id 1a2b3c4d", "sesh thread pin --id 1a2b3c4d --after 9f8e7d6c", "sesh thread pin --id 1a2b3c4d --bottom"},
	},
	"thread unpin": {
		summary:  "remove a thread's manual ordering — it rejoins the auto-sorted block. (A divider can't be un-pinned; delete it instead.)",
		usage:    "sesh thread unpin [--id <id>] [--machine <m>]",
		examples: []string{"sesh thread unpin --id 1a2b3c4d"},
	},
	"thread tag": {
		summary:  "add and/or remove tags on a thread (repeatable --add/--remove)",
		usage:    "sesh thread tag --id <id> [--add <tag>]... [--remove <tag>]... [--machine <m>]",
		examples: []string{"sesh thread tag --id 1a2b3c4d --add wip --add urgent", "sesh thread tag --id 1a2b3c4d --remove wip"},
	},
	"thread archive": {
		summary:  "archive (park) a FINISHED thread, or --unarchive to restore it. Archiving refuses a thread that is still flagged or still running, naming every unmet condition and its remedy — clear the flag and stop it, or pass --force to park it as it is. Un-archiving is never gated",
		usage:    "sesh thread archive --id <id> [--unarchive] [--force] [--machine <m>]",
		examples: []string{"sesh thread archive --id 1a2b3c4d", "sesh thread archive --id 1a2b3c4d --unarchive", "sesh thread archive --id 1a2b3c4d --force"},
	},
	"thread delete": {
		summary:  "delete a thread's record (refuses a live thread unless --force, which orphans the agent); never infers the id",
		usage:    "sesh thread delete --id <id> [--force] [--machine <m>]",
		examples: []string{"sesh thread delete --id 1a2b3c4d", "sesh thread delete --id 1a2b3c4d --force"},
	},
	"thread resume": {
		summary:  "revive a dead thread into a new headed tmux pane, restoring its conversation (also top-level `sesh resume`)",
		usage:    "sesh thread resume --id <id> [--force] [--machine <m>] [--json]",
		long:     heldBackgroundSessionHelp,
		examples: []string{"sesh thread resume --id 1a2b3c4d", "sesh thread resume 1a2b3c4d", "sesh thread resume --id 1a2b3c4d --force"},
	},
	"thread headful": {
		summary:  "promote a live headless thread into a headed tmux pane; 409 if a turn is in flight, N/A for a codex thread with no first turn yet",
		usage:    "sesh thread headful --id <id> [--force] [--machine <m>] [--json]",
		long:     heldBackgroundSessionHelp,
		examples: []string{"sesh thread headful --id 1a2b3c4d", "sesh thread headful 1a2b3c4d", "sesh thread headful --id 1a2b3c4d --force"},
	},
	"thread realize": {
		summary:  "convert a VIRTUAL grouping thread in place into a real thread — sets the agent kind and cwd; the result is exactly a fresh never-started headless thread (id, children, tags, holds and ticket bindings all survive), so enter it or send-headless afterwards to start the conversation. --cwd defaults to the cwd stored at creation and is required if none was; --id must be explicit (a prefix resolves; the current thread is never inferred). Refuses a non-virtual thread loudly.",
		usage:    "sesh thread realize --id <id> --agent <claude|codex|pi|mypi> [--cwd <dir>] [--model <m>] [--machine <m>] [--json]",
		examples: []string{"sesh thread realize --id 1a2b3c4d --agent claude --cwd ~/proj", "sesh thread realize --id 1a2b3c4d --agent pi"},
	},
	"thread grid": {
		summary:  "emit the live thread grid rows (head, busy, attachment, machine, agent, name, id); optionally archived and/or across the mesh",
		usage:    "sesh thread grid [--archived] [--all-machines] [--machine <m>] [--json]",
		examples: []string{"sesh thread grid --all-machines", "sesh thread grid --json"},
	},
	"thread snapshot": {
		summary:  "emit this daemon's per-thread runtime snapshot rows (head, busy, attachment, agent, name, id)",
		usage:    "sesh thread snapshot [--machine <m>] [--json]",
		examples: []string{"sesh thread snapshot --json"},
	},

	"ticket": {
		summary:  "ticket layer (create | list | get | find | set | delete | set-status | import | unbind | move | needs-input | send-prompt); auto-routes to the configured ticket owner",
		usage:    "sesh ticket <create|list|get|find|set|delete|set-status|import|unbind|move|needs-input|send-prompt>",
		examples: []string{"sesh ticket create --name fix-login", "sesh ticket set-status --id t1 --status ready"},
	},
	"schedule": {
		summary: "scheduled work (message | spawn | list | show | runs | pause | resume | archive | unarchive | remove | prune | edit | run-now): a cron/interval/one-shot clock that delivers a message into an existing thread or spawns a new thread, with state-aware rules. A schedule lives on the machine that EXECUTES it (a message on its target's owner — `message` auto-routes there; a spawn where its cwd is) and is never replicated.",
		usage:   "sesh schedule <message|spawn|list|show|runs|pause|resume|archive|unarchive|remove|prune|edit|run-now>",
		long:    "WHEN is one of --cron '<5 fields>' | --every <dur> | --at <instant>, in --tz (default: the owning machine's zone, recorded on the schedule and printed back). Occurrences missed while the daemon was down are never replayed: --catchup skip (default) rolls forward and counts them, --catchup once fires one catch-up run. --not-before/--not-after/--max-fires bound a schedule's life. Every run ends in a recorded outcome — fired, skipped: <why>, or failed: <err> (`schedule runs`) — and a schedule failing [schedules] disable_after_failures (10) times running is disabled loudly. A message run reads the target's live state first: on hold or archived ⇒ skipped (--ignore-hold/--allow-archived override), --if <words> must all hold, --if idle implies a 60s quiet dwell (--idle-for), a busy target is skipped unless --when-busy send, a headless target gets a headless turn (or --when-headless revive|skip), and a pane paste goes through the typing guard — a typing viewer SKIPS the run. A spawn run creates a thread (headless by default; --headed for a pane), gives it the prompt, and applies --on-turn-end (keep by default) at its first turn end; --if-previous skip (default) never overlaps a run that is still going; run threads have auto-flagging disabled unless --flag-on-end. `run-now` fires a schedule immediately (--force bypasses the guards) — the way to test one. [schedules] enabled = false in config.toml stops a machine firing anything. LIFECYCLE: every schedule is in exactly one state — active (will fire), paused (off by hand, resumable), spent (its clock is exhausted: a one-shot that fired, max_fires reached, not_after passed — nothing can make it fire again), broken (the failure breaker tripped; needs a human) or archived (set aside deliberately, or carried there by archiving its target thread). `list` shows active/paused/broken and names how many it held back; --all or --state <s> shows the rest. Only `prune` ever deletes a record and only when you run it: spent and archived schedules are kept as history, since each carries the text that was actually scheduled plus its runs.",
		examples: []string{
			"sesh schedule message --id 1a2b3c4d --every 20m --text 'Continue with the plan' --if idle --idle-for 10m --when-headless skip --max-fires 30",
			"sesh schedule spawn --agent pi --cwd ~/dev/proj --cron '0 9 * * 1-5' --prompt 'Review the CI failures since yesterday' --parent 7f1dfe3a",
			"sesh schedule list --all-machines",
			"sesh schedule run-now --id nightly --force",
		},
	},
	"schedule message": {
		summary:  "schedule a message into an EXISTING thread (created on the thread's owner — auto-routed); rules decide what happens when the target is headless, busy, on hold, archived, or being typed into",
		usage:    "sesh schedule message --id <thread> --text <s> (--cron <expr> | --every <dur> | --at <instant>) [--name <n>] [--tz <zone>] [--catchup <skip|once>] [--not-before <t>] [--not-after <t>] [--max-fires <n>] [--when-headless <turn|revive|skip>] [--when-busy <skip|send>] [--if <words>] [--idle-for <dur>] [--ignore-hold] [--allow-archived] [--respect-typing <dur>] [--json] [--machine <m>]",
		examples: []string{"sesh schedule message --id 1a2b3c4d --every 20m --text 'Continue with the plan. If blocked, say so and stop.' --if idle --idle-for 10m --when-headless skip --max-fires 30 --not-after '2026-09-20 18:00'", "sesh schedule message --id 1a2b3c4d --cron '0 9 * * 1-5' --text 'Morning status?' --when-headless revive"},
	},
	"schedule spawn": {
		summary:  "schedule a NEW thread in a directory with a prompt, on this machine (or --machine); headless by default, --on-turn-end keep by default, never overlapping a run that is still going",
		usage:    "sesh schedule spawn --agent <a> --cwd <dir> (--prompt <s> | --prompt-file <f>) (--cron <expr> | --every <dur> | --at <instant>) [--name <n>] [--tz <zone>] [--catchup <skip|once>] [--not-before <t>] [--not-after <t>] [--max-fires <n>] [--headed] [--into-session <s>] [--parent <id>] [--model <m>] [--yolo | --sandbox] [--name-template <t>] [--if-previous <skip|spawn-anyway|stop-previous>] [--on-turn-end <keep|stop|archive|stop+archive|delete>] [--max-runtime <dur>] [--flag-on-end] [--json] [--machine <m>]",
		examples: []string{"sesh schedule spawn --agent pi --cwd ~/dev/proj --cron '0 9 * * 1-5' --prompt 'Review the CI failures since yesterday and summarise' --parent 7f1dfe3a", "sesh schedule spawn --agent claude --cwd ~/dev/proj --every 6h --prompt-file ~/prompts/audit.md --on-turn-end stop+archive --max-runtime 30m"},
		long: `Each run creates a NEW thread and gives it the prompt: headless by default (no
pane, a headless turn), or ` + "`--headed`" + ` for a real pane.

WHAT THE RUN'S WORKER KNOWS ABOUT ITSELF. A run's thread is created at fire
time, so its prompt cannot name it. The worker asks:

  TID=$("$SESH_BIN" whoami) || exit 1

and gets the uuid of the thread it is running as. In a HEADLESS run that answer
is verified by the daemon that launched the turn (source: turn — it confirms the
asking process is inside the turn's own process tree); in a ` + "`--headed`" + ` run it
comes from the pane marker. Either way it is the id to pass to anything that
records, publishes or attaches on the run's behalf.

The $SESH_THREAD_ID in the same environment is NOT that contract: it is
inherited by every descendant, including any process the worker detaches, so
` + "`whoami`" + ` refuses it on its own. $SESH_BIN is the launching daemon's own
binary — prefer it to a bare ` + "`sesh`" + `, which from a login shell may be a
wrapper function or an older install.`,
	},
	"schedule list": {
		summary:  "list schedules (this machine; --all-machines fans out to every reachable peer). Shows the LIVE states — active, paused, broken — and reports how many spent/archived records it held back",
		usage:    "sesh schedule list [--all-machines] [--thread <id>] [--state <s>] [--all] [--json] [--machine <m>]",
		examples: []string{"sesh schedule list", "sesh schedule list --all", "sesh schedule list --state spent", "sesh schedule list --all-machines --json"},
	},
	"schedule show": {
		summary:  "print one schedule in full: definition, rules, next/last fire, counters",
		usage:    "sesh schedule show --id <id|prefix|name> [--json] [--machine <m>]",
		examples: []string{"sesh schedule show --id nightly"},
	},
	"schedule runs": {
		summary:  "the run history of a schedule, newest first (outcome, detail, the thread a spawn made)",
		usage:    "sesh schedule runs --id <id|prefix|name> [--limit <n>] [--json] [--machine <m>]",
		examples: []string{"sesh schedule runs --id nightly --limit 5"},
	},
	"schedule pause": {
		summary:  "stop a schedule firing until resumed, keeping it in the default listing (its backlog is never replayed). For one you are DONE with, `archive` instead",
		usage:    "sesh schedule pause --id <id|prefix|name> [--machine <m>]",
		examples: []string{"sesh schedule pause --id nightly"},
	},
	"schedule resume": {
		summary:  "put a paused, archived or broken schedule back on the clock; next fire is recomputed from now. A record whose window closed meanwhile comes back `spent`, and says so",
		usage:    "sesh schedule resume --id <id|prefix|name> [--machine <m>]",
		examples: []string{"sesh schedule resume --id nightly"},
	},
	"schedule archive": {
		summary:  "set a schedule aside: it stops firing and leaves the default listing, record and run history kept. The right verb for a schedule you are finished with — archiving its TARGET THREAD archives it too, and un-archiving the thread brings it back",
		usage:    "sesh schedule archive --id <id|prefix|name> [--machine <m>]",
		examples: []string{"sesh schedule archive --id backstop-0400"},
	},
	"schedule unarchive": {
		summary:  "put an archived schedule back on the clock (next fire recomputed from now; a closed window lands in `spent`)",
		usage:    "sesh schedule unarchive --id <id|prefix|name> [--machine <m>]",
		examples: []string{"sesh schedule unarchive --id backstop-0400"},
	},
	"schedule remove": {
		summary:  "delete ONE schedule and its run history",
		usage:    "sesh schedule remove --id <id|prefix|name> [--machine <m>]",
		examples: []string{"sesh schedule remove --id nightly"},
	},
	"schedule prune": {
		summary:  "delete the inert records in bulk — spent by default, optionally archived/paused, optionally older than --before. The ONLY sweep, and it never runs on its own; `active` and `broken` are refused (one is live work, the other a problem report). Use --dry-run first",
		usage:    "sesh schedule prune [--state <s>] [--before <t>] [--thread <id>] [--dry-run] [--json] [--machine <m>]",
		examples: []string{"sesh schedule prune --dry-run", "sesh schedule prune --state spent,archived --before 2026-09-01"},
	},
	"schedule edit": {
		summary:  "change a schedule's clock, bounds, name, text or prompt (a changed clock recomputes the next fire)",
		usage:    "sesh schedule edit --id <id|prefix|name> [--cron <expr> | --every <dur> | --at <instant>] [--name <n>] [--tz <zone>] [--catchup <skip|once>] [--not-after <t>] [--max-fires <n>] [--text <s>] [--prompt <s>] [--json] [--machine <m>]",
		examples: []string{"sesh schedule edit --id nightly --cron '30 8 * * 1-5'", "sesh schedule edit --id heartbeat --text 'Carry on.'"},
	},
	"schedule run-now": {
		summary:  "fire a schedule immediately and print the run's outcome (the way to test one); --force bypasses its guards",
		usage:    "sesh schedule run-now --id <id|prefix|name> [--force] [--json] [--machine <m>]",
		examples: []string{"sesh schedule run-now --id nightly", "sesh schedule run-now --id heartbeat --force"},
	},
	"blob": {
		summary:  "content-addressed file store (add | ls | get | rm | path | expand). Files are referenced from prompts by an @blob(<hex>) token (from `blob add`) and expanded to absolute paths on send/copy. Routes per --machine like tickets",
		usage:    "sesh blob <add|ls|get|rm|path|expand>",
		examples: []string{"sesh blob add ~/shot.png", "cat prompt.txt | sesh blob expand"},
	},
	"fs": {
		summary:  "generic, policy-free filesystem primitive the daemon serves over its API. `fs list` returns the immediate SUBDIRECTORIES of an allow-listed (home-rooted) path on the daemon's host; routes per --machine. Powers the Obsidian new-thread cwd pickers on mobile (no local fs access)",
		usage:    "sesh fs <list>",
		examples: []string{"sesh fs list --path ~/dev", "sesh fs list --path ~/mysetup --machine macbook --json"},
	},
	"fs list": {
		summary:  "list the immediate subdirectories of a home-rooted path on the daemon's host (a path outside the home dir is refused loudly)",
		usage:    "sesh fs list --path <p> [--machine <m>] [--json]",
		examples: []string{"sesh fs list --path ~/dev", "sesh fs list --path ~/mysetup --machine macbook --json"},
	},
	"host-cmd": {
		summary:  "named commands a machine declares in <SESH_HOME>/host-commands/*.toml, run by that machine's daemon on request (argv from the manifest only; callers supply declared arg values, never a shell). Routes per --machine, so a client with no shell there can still run them",
		usage:    "sesh host-cmd <list|run>",
		examples: []string{"sesh host-cmd list --machine macbook", "sesh host-cmd run --provider boxyard --command create-box --arg name=scratch --machine macbook"},
	},
	"host-cmd list": {
		summary:  "list the providers and commands the daemon's host declares",
		usage:    "sesh host-cmd list [--machine <m>] [--json]",
		examples: []string{"sesh host-cmd list", "sesh host-cmd list --machine macbook --json"},
	},
	"host-cmd run": {
		summary:  "run one declared command and wait for it; prints its stdout and stderr and exits non-zero when the command failed, timed out or could not start",
		usage:    "sesh host-cmd run --provider <p> --command <c> [--arg <name=value>]... [--machine <m>] [--json]",
		examples: []string{"sesh host-cmd run --provider boxyard --command create-box --arg name=scratch", "sesh host-cmd run --provider tmp --command make-dir --machine macbook --json"},
	},
	"blob add": {
		summary:  "store a file (or --stdin bytes); prints the @blob(<hex>) token to paste into a prompt. Idempotent (content-addressed: identical bytes dedup)",
		usage:    "sesh blob add <path> [--name <n>] [--machine <m>] [--json]   |   sesh blob add --stdin --name <n> [--machine <m>]",
		examples: []string{"sesh blob add ~/Pictures/bug.png", "pngpaste - | sesh blob add --stdin --name shot.png"},
	},
	"blob ls": {
		summary:  "list stored blobs (token, size, name)",
		usage:    "sesh blob ls [--machine <m>] [--json]",
		examples: []string{"sesh blob ls", "sesh blob ls --machine macbook --json"},
	},
	"blob get": {
		summary:  "write a blob's raw bytes to stdout (by hash or unambiguous prefix)",
		usage:    "sesh blob get <hash> [--machine <m>]",
		examples: []string{"sesh blob get 9f3ac1b2d4e5 > out.png"},
	},
	"blob rm": {
		summary:  "delete a blob (manual GC; no reference check — a prompt still pointing at it will fail loudly on expand)",
		usage:    "sesh blob rm <hash> [--machine <m>]",
		examples: []string{"sesh blob rm 9f3ac1b2d4e5"},
	},
	"blob path": {
		summary:  "print a blob's absolute path on the targeted daemon (what its token expands to there)",
		usage:    "sesh blob path <hash> [--machine <m>]",
		examples: []string{"sesh blob path 9f3ac1b2d4e5"},
	},
	"blob expand": {
		summary:  "stdin→stdout filter: replace every @blob(<hex>) with the blob's absolute path on the targeted daemon; an unknown blob is a loud error",
		usage:    "sesh blob expand [--machine <m>]",
		examples: []string{"sesh ticket get --id t1 --field prompt | sesh blob expand"},
	},
	"ticket create": {
		summary:  "create a ticket with a name and optional prompt",
		usage:    "sesh ticket create --name <name> [--prompt <text>] [--machine <m>] [--json]",
		examples: []string{"sesh ticket create --name fix-login --prompt 'fix the OAuth redirect'"},
	},
	"ticket list": {
		summary:  "list tickets (id, status, name, thread); --thread filters to one thread, --current auto-detects the calling pane's thread, --all-machines fans out across the mesh (machine + thread name per ticket)",
		usage:    "sesh ticket list [--thread <id>] [--current] [--all-machines] [--local] [--summary] [--machine <m>] [--json]",
		examples: []string{"sesh ticket list", "sesh ticket list --current --json", "sesh ticket list --all-machines --json"},
	},
	"ticket get": {
		summary:  "fetch one ticket; --field prints a single field raw (id|name|prompt|status|thread|created|closed|notes) for clipboard/agent capture",
		usage:    "sesh ticket get --id <id> [--field <name>] [--machine <m>] [--json]",
		examples: []string{"sesh ticket get --id t1 --json", "sesh ticket get --id t1 --field prompt"},
	},
	"ticket find": {
		summary:  "resolve a ticket by id ACROSS THE MESH (fans out to peers) and return the ticket + its owning machine + bound-thread context in one call; the mechanism behind the Obsidian ticket note. A ticket found nowhere prints 'not found' (exit 0)",
		usage:    "sesh ticket find --id <id> [--local] [--json]",
		examples: []string{"sesh ticket find --id 7e108848 --json", "sesh ticket find --id t1 --local"},
	},
	"ticket set": {
		summary:  "partial update of a ticket's text fields (name, prompt, notes); status/thread go through set-status",
		usage:    "sesh ticket set --id <id> [--name <text>] [--prompt <text>] [--notes <text>] [--append-note <text>] [--machine <m>] [--json]",
		examples: []string{"sesh ticket set --id t1 --prompt 'updated work'", "sesh ticket set --id t1 --append-note 'investigated; see commit abc123'"},
	},
	"ticket delete": {
		summary:  "delete a ticket record (no thread or pane is touched)",
		usage:    "sesh ticket delete --id <id> [--machine <m>]",
		examples: []string{"sesh ticket delete --id t1"},
	},
	"ticket set-status": {
		summary:  "set a ticket's status (triage|ready|active|done|dropped); --thread binds the thread (required for active); --note appends a note (e.g. on close)",
		usage:    "sesh ticket set-status --id <id> --status <triage|ready|active|done|dropped> [--thread <id>] [--note <text>] [--machine <m>] [--json]",
		examples: []string{"sesh ticket set-status --id t1 --status active --thread 1a2b3c4d", "sesh ticket set-status --id t1 --status done --note 'fixed in abc123'"},
	},
	"ticket import": {
		summary:  "land a ticket record (JSON on stdin, from `ticket get --json`) on a daemon, preserving its id; binding cleared, active→ready. Landing half of a cross-machine ticket move",
		usage:    "sesh ticket get --machine <src> --id <id> --json | sesh ticket import --machine <dst> [--json]",
		examples: []string{"sesh ticket get --machine macbook --id t1 --json | sesh ticket import --machine mymain"},
	},
	"ticket unbind": {
		summary:  "detach a ticket from its thread (clears the binding; an active ticket becomes ready) — 'remove from thread'",
		usage:    "sesh ticket unbind --id <id> [--machine <m>] [--json]",
		examples: []string{"sesh ticket unbind --id t1"},
	},
	"ticket move": {
		summary:  "relocate a ticket to another machine's daemon, carrying every blob its prompt references (so a cross-machine bind keeps the ticket co-located with its thread). Daemon-coordinated by the invoked daemon; aborts loudly before deleting the source on any failure",
		usage:    "sesh ticket move --id <id> --to <machine> [--from <machine>]",
		examples: []string{"sesh ticket move --id t1 --to macbook", "sesh ticket move --id t1 --from macstudio --to macbook"},
	},
	"ticket needs-input": {
		summary:  "report whether a ticket needs input or a restart, with its status and the bound thread's head/busy axes",
		usage:    "sesh ticket needs-input --id <id> [--machine <m>] [--json]",
		examples: []string{"sesh ticket needs-input --id t1 --json"},
	},
	"ticket send-prompt": {
		summary:  "send a ticket's prompt into its bound thread; by default prepends the ticket's name + id (the [ticket] send_prepend config default; --prepend/--no-prepend overrides per call). Uses the same transport as thread send: literal RPC steering for Pi (draft untouched), typing-guarded terminal paste for other headed agents.",
		usage:    "sesh ticket send-prompt --id <id> [--prepend | --no-prepend] [--respect-typing <dur>] [--typing-deadline <dur>] [--on-typing <defer|wait|skip>] [--machine <m>]",
		examples: []string{"sesh ticket send-prompt --id t1", "sesh ticket send-prompt --id t1 --no-prepend"},
	},

	"tui": {
		summary:  "launch the live cross-machine thread-grid TUI (a thin client over the daemon; Enter navigates/attaches)",
		usage:    "sesh tui [--all-machines] [--show-offline] [--cursor] [--filter] [--expand] [--cwd <dir> | --cwd-tree <dir>] [--view <name>] [--sidebar] [--sidebar-filter-style <style>] [--columns <c1,c2,…>] [--editor <cmd>] [--machine <m>]",
		long:     "The grid is driven by a COMMAND PALETTE plus a small fixed keymap. `p` opens the palette: fuzzy-search every command by description or id, ↑/↓ move, enter runs it on the selected thread, esc cancels (a mouse click on a row runs it too). Every action lives there — including the ones with no key at all (go to a thread by uuid, hold-until-a-date, add/remove a tag, set the parent, new virtual group, new divider, pin, fork, delete, show/hide offline machines, show/hide the per-machine sync status lines, quit). `?` lists the whole keymap, one binding per line, scrollable; the bottom line carries only a \"? keys · p commands\" hint. Keys that carry a default binding: ↑/↓ move · ^j/^k scroll · ←/→ fold · ^h/^l pan columns · enter nav · / filter · tab view picker (a popup listing every view, opening on the CURRENT one — tab/↑↓ move, enter or a mouse click applies, esc cancels) · p command palette · f toggle the needs-attention flag (^f toggles auto-flagging) · h hold until tomorrow / release · r rename · u unpin · m move mode (reorder pinned rows) · K tickets · I thread details (a read-only popup of all of the selected thread's fields, scrollable with ↑/↓/^j/^k or the wheel) · i toggle ID column · w toggle the column-width cap · y full uuid · n notify · x stop · a archive INSTANTLY (U undoes the most recent archive — a session-LIFO stack) · R refresh · esc/q quit. ctrl+c also always quits and cannot be rebound, so no config can leave the TUI with no way out. Rebind any command with [[tui.key]] (command = the command id from `?`, key = a key string like \"F\" or \"ctrl+f\"): the first entry for a command REPLACES its default keys, further entries add more, and an empty key unbinds it (leaving it palette-only). An unknown command id, an unusable key name, or two entries fighting over one key is a loud startup error. A VIEW RING hands ONE key the two or three views you actually live in, instead of Tab-walking the whole picker: [tui] view_ring = [\"active\", \"flagged\"] names them (built-ins or [[tui.views]] names) and the `view-ring` command steps to the next, wrapping — from a view the ring does not mention it enters at the FIRST entry. It carries no default key; bind one with [[tui.key]] (the cockpit's Shift+F12 focuses the traveling sidebar and injects that key into it). Unknown, ambiguous or repeated names refuse at startup, and pressing it with no ring configured is a loud refusal naming the setting rather than a dead key. `goto-uuid` jumps the selection to a thread by uuid: a line prompt takes the full uuid or the short 8-character form, and the cursor lands on that thread — staying in the current view when it already shows it, otherwise switching to the FIRST view in display order that does (so an archived thread lands you in `archived`, a parked one in `on hold`). It LOCATES, it does not enter — Enter still does that. A uuid that matches nothing, matches several threads, or names one the grid is hiding (an offline machine's, a peer's on a self-only grid, one the active filter drops) is refused with a loud line naming the reason. Setting the parent has two commands: `set-parent` opens an interactive picker (type to filter, enter to apply) listing the same machine's threads minus the thread itself, its descendants and dividers, plus a (root) entry that detaches it; `set-parent-uuid` is the original paste-a-uuid prompt. Mouse: click a row to select it, double-click to enter it, click the ▸/▾ fold marker to collapse/expand a subtree; the wheel moves the selection (Shift+wheel pans columns). The default `active` view shows non-archived threads plus archived ones that are still headful or RUNNING, and hides on-hold threads — i.e. (flagged OR not archived OR headful OR running) AND not on hold — so an archived thread stays visible while its agent is working, whether that is a live pane or a HEADLESS turn in flight (◌▶), and drops out once it is quiet; a FLAGGED thread is shown regardless of archived (attention beats parking; unflag to re-hide), but an ON-HOLD thread never shows in active whatever its state (hold beats both flag and running — its ⚑ shows in the `on hold` view); archived rows are marked ⊘ in the state gutter, and PARKED rows carry a hold sigil in the LEADING gutter cell — ⧗ held by its own deadline, ⧖ held by an ancestor's (which cannot be cleared, only released), blank not held; that cell is shared with move mode's ↕, which wins while a row is being moved. Launch-time CWD scopes are orthogonal to both the views and the interactive fuzzy filter: --cwd <dir> admits only threads whose stored working directory exactly matches <dir>; --cwd-tree <dir> also admits path descendants (path-aware, so /work/app2 is not below /work/app). A path inside the invoking user's home is compared owner-portably as ~/… across machines. --view <name> chooses the first view without removing any built-in or configured view; the mt wrappers use --view all. Columns are capped at a max width by default so a long name/cwd can't blow out the layout — `w` toggles the cap off to read clipped text in full; set the default with [tui] max_column_widths and per-column caps with [[tui.column_width]]. Threads on an OFFLINE mesh machine are hidden by default (their owner can't be reached, so entering/mutating them would hang then fail); the OFFLINE footer line that reports the count is hidden by default with the other per-machine status lines (the toggle-machine-status command shows them), and the toggle-offline command reveals the threads. Shells view (S): every live tmux session on every reachable machine, classified shell/agent/ghost/stale — the sessions the grid cannot show, because a session sesh did not create has no thread record. It is a list surface like the grid and scrolls like one (↑/↓ or j/k with the viewport following, ^j/^k half-page, / to filter over name+machine+path, wheel to move, click to select, double-click to enter); enter jumps to a session, P promotes it to a tracked shell thread, x kills it (confirmed — the confirmation names the agent threads that would drop to headless), R refreshes, esc closes. Tickets view (K): list a thread's tickets (defaults to ACTIVE; tab filters by status incl. all), drill in, edit name/prompt in $EDITOR, change status/thread, send/delete; n creates a new ticket bound to the thread. --editor sets the field editor (else [tui] editor, else $EDITOR). --sidebar is the persistent-pane mode (issue #8): a narrow name-only layout for a long-lived cockpit pane, where entering a thread does NOT quit the TUI — the nav happens and focus hands to the sibling pane, so the sidebar stays ambient beside the agent — and a SINGLE mouse click enters a thread (a jump list, no double-click; the ▸/▾ marker still folds). Moving the selection FOLLOWS IMMEDIATELY: the cockpit previews the selected thread with focus staying in the sidebar — including across machines (the traveling sidebar rides the master window switch; live headful threads only, a preview never revives; while a preview is in flight further moves coalesce into one catch-up nav). Enter/click commits focus to the thread pane. The cursor also TRACKS the cockpit in the other direction: a thread switch made from the cockpit side moves the selection onto that thread, driven by the bell `sesh tmux nav` rings after every successful nav (read on a cheap timer, with a slower backstop for moves sesh never saw). It moves only when what the master window shows actually CHANGES, so browsing past a row the follow policy skips is never yanked back, and a thread the current view does not contain leaves the cursor alone rather than switching views. esc/q never quit in sidebar mode — the keymap binds them to `dismiss` there instead, clearing the error/note lines (which would otherwise persist forever in a pane that never quits), because a persistent pane must not die to a stray keystroke; a successful nav/follow also clears a stale error; ctrl+c is the deliberate kill and hide/show belongs to the cockpit's toggle binding. A MAXIMIZED sidebar (pane >= 80 cols, e.g. the cockpit's zoom) adaptively renders the full grid column set instead of name-only, and swaps back when restored.",
		examples: []string{"sesh tui --all-machines", "sesh tui --cursor --filter", "sesh tui --cwd . --view all", "sesh tui --cwd-tree ~/mysetup --view all", "sesh tui --editor vim"},
	},
	"info": {
		summary:  "describe one thread: record, both state axes, attachment, tmux locator, and its tickets (current thread inferred when no id)",
		usage:    "sesh info [<id>] [--id <id>] [--machine <m>] [--json] [--allow-unverified]",
		examples: []string{"sesh info", "sesh info 1a2b3c4d --json", "sesh info --json | jq -r 'select(.verified) | .thread.id'"},
		long: `Describe one thread. With no id the CURRENT thread is inferred, and the output
says HOW it was inferred — the "source" line (JSON: "source" + "verified"):

  explicit  you named the thread; nothing was guessed.
  pane      VERIFIED — read from the @sesh-thread-id marker on the tmux pane this
            command actually runs in. It cannot be inherited by a process
            living somewhere else.
  turn      VERIFIED — this process has no pane but sits inside the process tree
            the local daemon created for that thread's HEADLESS TURN, confirmed
            by ancestry. This is how a scheduled/headless worker identifies
            itself; a process outside that tree cannot claim it.
  harness   VERIFIED, conditionally — your agent harness's own session id
            ($CLAUDE_CODE_SESSION_ID) is recorded against exactly one thread.
            This is a claim you present rather than a fact read from your
            container, so it is accepted only when the calling directory
            corroborates it AND that thread has a live pane. It identifies a
            REPARENTED agent, whose tool calls reach neither its pane nor its
            pane's pid.
  env       UNVERIFIED — there is no tmux pane here, the daemon does not
            recognise this process as one of its own turns or agent sessions,
            so the answer rests
            on $SESH_THREAD_ID alone. That variable is frozen at launch and
            INHERITED by every descendant, so a detached or background process
            can carry a perfectly valid id belonging to an unrelated thread.

An UNVERIFIED answer is announced on stderr, and it is corroborated against the
calling directory: if the named thread's cwd is unrelated to where you are
standing, sesh REFUSES rather than guess. Pass --id to say which thread you
mean, or --allow-unverified to use $SESH_THREAD_ID anyway. (--allow-unverified
is a pseudo-global: every verb that infers the current thread accepts it.)

Before doing anything DESTRUCTIVE to "yourself" — compacting, sending, stopping
— do not read this verb's id at all. Use ` + "`sesh whoami`" + `, which is the same
resolution with the safe default: it prints the uuid only when the identity is
VERIFIED and exits non-zero otherwise.

  TID=$(sesh whoami) || exit 1`,
	},
	"whoami": {
		summary:  "print the CURRENT thread's uuid, but only when the identity is VERIFIED — exit non-zero when it rests on an inherited $SESH_THREAD_ID (the safe-by-default twin of `sesh info`)",
		usage:    "sesh whoami [--json] [--allow-unverified]",
		examples: []string{"sesh whoami", "TID=$(sesh whoami) || exit 1", "sesh whoami --json"},
		long: `Answer "may I act as this thread?" — and answer it with the EXIT CODE.

  exit 0   stdout is the full uuid and the identity is VERIFIED — the
           @sesh-thread-id marker on the tmux pane this process actually runs
           in, the local daemon confirming this process sits inside the tree it
           created for that thread's headless turn, or your agent harness's own
           session id matched against the thread the daemon recorded it against
           (that last one only when your directory corroborates it and the
           thread is still running).
  exit 1   stdout is EMPTY and stderr says why the identity cannot be trusted.

This is the same resolution ` + "`sesh info`" + ` does, with the opposite default.
` + "`info`" + ` is a DIAGNOSTIC: when the only evidence is $SESH_THREAD_ID it says so
(source: env, verified: false) and still exits 0, because refusing to describe a
thread is the wrong move when you are diagnosing. That makes the safe reading of
it optional, and an optional ritual is one nobody performs.

$SESH_THREAD_ID is frozen into the process environment at launch and INHERITED
by every descendant, including detached and background processes that are not
that thread at all — a claude background job hosted by the machine-global
` + "`claude daemon run`" + ` carries whichever pane's env started that daemon. So the
variable can name a perfectly valid thread belonging to unrelated work, and
signing, attaching or acting as it misattributes silently.

Three distinct refusals, each with its own text: the inherited id is
CONTRADICTED by the calling directory; it is uncontradicted but still
unverified (absence of contradiction is not evidence); or nothing identifies
this process at all — which is an answer, not a failure. An agent with no sesh
identity should say what it actually is, not borrow an id.

IN A DAEMON-LAUNCHED HEADLESS TURN — a ` + "`sesh schedule spawn --headless`" + ` run, or
any ` + "`thread send-headless`" + ` turn — there is no pane, but the daemon that
started the turn remembers its root process and confirms by ancestry, so whoami
answers with that thread's uuid (source: turn). That is the supported way for a
scheduled worker to identify itself, and it is the only one: the $SESH_THREAD_ID
in the same environment is still just a hint, and a process that merely
INHERITED it — one the turn detached, or anything outside the turn's process
tree — is refused exactly as before. $SESH_BIN in that environment is the
daemon's own binary; use it rather than a bare ` + "`sesh`" + `, which from a login
shell may be a wrapper function or an older install.

IF YOU ARE A REPARENTED AGENT — tool calls that run detached, so neither
$TMUX_PANE nor process ancestry reaches your own pane — your harness's session id
is what identifies you, and a wrong $SESH_THREAD_ID is named as wrong rather than
silently ignored. And when nothing resolves at all, the refusal ends with what the
daemon DOES know about your directory: the one live thread registered there, if
there is exactly one. That is a LEAD to confirm, never an answer. "Could not
resolve" is not "you are not a thread" — an agent that concluded the second from
the first signed as something it was not.

whoami takes no thread argument: naming a thread would make the answer
"explicit", i.e. trivially verified. To describe another thread use
` + "`sesh info --id <thread>`" + `. It is not routable either — a peer would read its
OWN pane and environment and answer confidently about a different machine.`,
	},
	"mesh": {
		summary:  "print the merged cross-machine view from the local daemon's cache (every machine's threads with live state + freshness)",
		usage:    "sesh mesh [--machine <m>] [--json]",
		examples: []string{"sesh mesh", "sesh mesh --json"},
	},
	"tail": {
		summary:  "print the last N transcript lines of a thread (default 20); current thread inferred when no id",
		usage:    "sesh tail [<id>] [-n <n>] [--machine <m>]",
		examples: []string{"sesh tail", "sesh tail 1a2b3c4d -n 50"},
	},
	"transcript": {
		summary:  "print a thread's whole transcript dump; current thread inferred when no id",
		usage:    "sesh transcript [<id>] [--machine <m>]",
		examples: []string{"sesh transcript", "sesh transcript 1a2b3c4d"},
	},
	"subscribe": {
		summary:  "subscribe a thread to a subscribee's completed turns (delivered into the subscriber; defaults subscriber to the current thread)",
		usage:    "sesh subscribe <subscribee-id> [--from <subscriber-id>] [--allow-cycle] [--machine <m>]",
		examples: []string{"sesh subscribe 9f8e7d6c", "sesh subscribe 9f8e7d6c --from 1a2b3c4d"},
	},
	"unsubscribe": {
		summary:  "remove a subscription edge (stop delivering a subscribee's turns to the subscriber)",
		usage:    "sesh unsubscribe <subscribee-id> [--from <subscriber-id>] [--machine <m>]",
		examples: []string{"sesh unsubscribe 9f8e7d6c --from 1a2b3c4d"},
	},
	"subscriptions": {
		summary:  "list subscription edges (optionally for one thread)",
		usage:    "sesh subscriptions [<id>] [--machine <m>] [--json]",
		examples: []string{"sesh subscriptions", "sesh subscriptions 1a2b3c4d --json"},
	},
	"await": {
		summary:  "block until a thread's turn completes (busy → idle), then print its state; exits non-zero if its last headless turn failed (--json carries turn_error); polls the merged mesh view so any machine's thread is awaitable by id",
		usage:    "sesh await [<id>] [--id <id>] [--timeout <dur>] [--poll <dur>] [--machine <m>] [--json]",
		examples: []string{"sesh await 1a2b3c4d", "sesh await 1a2b3c4d --timeout 5m --json"},
	},
	"delegate": {
		summary:  "spawn a headless worker, send it a task, await the reply, print it, then archive the worker (--keep leaves it active); cross-machine via --machine",
		usage:    "sesh delegate --agent <pi|claude|codex> <task> [--cwd <dir>] [--name <name>] [--keep] [--timeout <dur>] [--sandbox|--yolo] [--no-inherit-env] [--machine <m>] [--json]",
		examples: []string{"sesh delegate --agent pi 'summarize this repo'", "sesh delegate --agent claude 'run the tests' --cwd ~/proj --keep"},
	},
	"copy": {
		summary:  "copy a thread's transcript into a local dir (--to-dir) or ship it to a peer and natively restore it there (--to, claude only; the TRANSCRIPT lands — register it as a thread with `thread adopt --session-id <agent session id>` on the peer)",
		usage:    "sesh copy [<id>] (--to-dir <dir>|--to <machine>) [--machine <m>]",
		examples: []string{"sesh copy 1a2b3c4d --to-dir ~/backups", "sesh copy 1a2b3c4d --to macbook"},
	},
	"backup": {
		summary:  "idempotent sha256 transcript backup of every local thread (or one --id) into a portable SQLite file; --machine RUNS the backup on that machine (its transcripts, its --to path)",
		usage:    "sesh backup --to <file> [--id <id>] [--machine <m>]",
		examples: []string{"sesh backup --to ~/sesh-backup.sqlite", "sesh backup --to b.sqlite --id 1a2b3c4d"},
	},
	"restore": {
		summary:  "reconstruct transcripts from a backup file into a dir (--to-dir, every agent) or at the agent's native path (--native, claude only). --id selects by SESH THREAD id; the file --native writes is named by the AGENT session id (which is also what `thread adopt --session-id` wants). --machine RUNS the restore on that machine, so --from/--to-dir are resolved on ITS filesystem",
		usage:    "sesh restore --from <file> (--to-dir <dir>|--native) [--id <id>] [--rewrite-cwd <dir>] [--force] [--machine <m>]",
		examples: []string{"sesh restore --from b.sqlite --to-dir ~/out", "sesh restore --from b.sqlite --id 1a2b3c4d --native --force"},
	},
	"resume": {
		summary:  "revive a dead thread into a new headed tmux pane, restoring its conversation (top-level alias of `sesh thread resume`)",
		usage:    "sesh resume <id> [--id <id>] [--machine <m>] [--json]",
		examples: []string{"sesh resume 1a2b3c4d"},
	},
	"import": {
		summary:  "import this machine's v1 sesh thread records into v2 (per-machine; idempotent; --dry-run previews)",
		usage:    "sesh import --from-v1 <v1-home> [--dry-run] [--machine <m>]",
		examples: []string{"sesh import --from-v1 ~/.sesh --dry-run", "sesh import --from-v1 ~/.sesh"},
	},
	"doctor": {
		summary:  "diagnose a sesh install: client-side checks (binary, config parsing, SESH_MACHINE) plus the daemon's checks; a fail sets a non-zero exit",
		usage:    "sesh doctor [--machine <m>] [--json]",
		examples: []string{"sesh doctor", "sesh doctor --json"},
	},
	"cwd-label": {
		summary:  "apply the [[cwd_label]] rules to a path and print the label (the same transform the TUI's CWD column uses); pure config, no daemon",
		usage:    "sesh cwd-label <path>",
		examples: []string{"sesh cwd-label ~/proj/sub"},
	},

	"context": {
		summary:  "a thread's custom CONTEXT: text its agent receives as standing instructions, attached to the thread instead of its working directory. claude/codex get it from SessionStart/UserPromptSubmit hooks sesh attaches to every agent it launches (once per version per session; a change reaches a running agent at its next prompt), pi/mypi in the system prompt of every turn. At most 8000 bytes",
		usage:    "sesh context <show|set|clear|edit> [--id <id>]",
		examples: []string{"sesh context set --file brief.md --id 1a2b3c4d", "sesh context show", "sesh context edit --id 1a2b"},
	},
	"context show": {
		summary:  "print a thread's context (nothing, with a note on stderr, when it has none); current thread inferred when no --id",
		usage:    "sesh context show [--id <id>] [--json] [--machine <m>]",
		examples: []string{"sesh context show --id 1a2b3c4d", "sesh context show --json"},
	},
	"context set": {
		summary:  "set a thread's context from --text or --file (- = stdin); the agent is told at its next prompt (pi: its next turn). Refuses more than 8000 bytes, the most every harness inlines whole",
		usage:    "sesh context set (--text <t>|--file <path>|--file -) [--id <id>] [--expect-hash <h>|none] [--json] [--machine <m>]",
		examples: []string{"sesh context set --file brief.md --id 1a2b3c4d", "echo 'Reply in French.' | sesh context set --file -"},
	},
	"context clear": {
		summary:  "remove a thread's context; an agent that received it is told it no longer applies",
		usage:    "sesh context clear [--id <id>] [--expect-hash <h>|none] [--json] [--machine <m>]",
		examples: []string{"sesh context clear --id 1a2b3c4d"},
	},
	"context edit": {
		summary:  "edit a thread's context in $VISUAL/$EDITOR and save it on exit (an empty file removes it); refuses to overwrite a context changed meanwhile, keeping your text in a file it names",
		usage:    "sesh context edit [--id <id>] [--machine <m>]",
		examples: []string{"sesh context edit", "sesh context edit --id 1a2b --machine macstudio"},
	},
	"context hook": {
		summary:  "INTERNAL: what an agent's hook runs to receive its thread's context (claude/codex via <SESH_HOME>/context-hook.sh, pi from the sesh-agent-state extension). Delivers only to a verified identity (pane marker or headless turn) whose session is the thread's own; prints nothing otherwise",
		usage:    "sesh context hook --agent <claude|codex|pi> [--session <id>] [--context-file]",
		examples: []string{"echo '{\"session_id\":\"…\",\"hook_event_name\":\"UserPromptSubmit\"}' | sesh context hook --agent claude"},
	},
	"env": {
		summary:  "a thread's environment variables: every launch and headless turn starts with them, and a change reaches a running agent's shell commands (claude and codex: next command; pi: next turn; `env set` says when one needs `thread restart`). Values stay on the owner in a 0600 file, never in the store or on peers; forks, children and delegate workers inherit them",
		usage:    "sesh env <show|set|unset|clear|edit> [--id <id>]",
		examples: []string{"sesh env set API_URL=https://staging.example --id 1a2b3c4d", "sesh env show", "sesh env unset API_URL", "sesh env edit --id 1a2b"},
	},
	"env show": {
		summary:  "list a thread's environment variables, values masked unless --reveal; current thread inferred when no --id",
		usage:    "sesh env show [--id <id>] [--reveal] [--json] [--machine <m>]",
		examples: []string{"sesh env show --id 1a2b3c4d", "sesh env show --reveal"},
	},
	"env set": {
		summary:  "set variables from KEY=VALUE arguments and/or --file (flags go first; arguments win over the file), and say how the change reaches the running agent. Refuses names sesh or zsh reserve",
		usage:    "sesh env set [--id <id>] [--file <path>|--file -] [--json] [--machine <m>] [KEY=VALUE...]",
		examples: []string{"sesh env set DEBUG=1 API_URL=https://staging.example", "sesh env set --id 1a2b --file staging.env"},
	},
	"env unset": {
		summary:  "remove variables from a thread; naming one it does not have is an error",
		usage:    "sesh env unset [--id <id>] [--json] [--machine <m>] KEY...",
		examples: []string{"sesh env unset DEBUG API_URL"},
	},
	"env clear": {
		summary:  "remove all of a thread's variables",
		usage:    "sesh env clear [--id <id>] [--json] [--machine <m>]",
		examples: []string{"sesh env clear --id 1a2b3c4d"},
	},
	"env edit": {
		summary:  "edit a thread's variables as KEY=VALUE lines in $VISUAL/$EDITOR and save them on exit; refuses to overwrite variables changed meanwhile, keeping your edit in a file it names",
		usage:    "sesh env edit [--id <id>] [--machine <m>]",
		examples: []string{"sesh env edit", "sesh env edit --id 1a2b --machine macstudio"},
	},
	"env hook": {
		summary:  "INTERNAL: claude's SessionStart and FileChanged hook, which points claude's shell at the thread's env file and refreshes it. Does nothing outside a pane sesh launched",
		usage:    "sesh env hook",
		examples: []string{"echo '{\"hook_event_name\":\"SessionStart\"}' | sesh env hook"},
	},
	"idle-stop": {
		summary:  "automatic stopping of idle threads: each daemon stops its own headful AGENT threads once idle longer than [idle_stop] after (or the thread's own override; a flagged thread without one uses [idle_stop] flagged_after when set). Stop = `thread stop`: the pane dies, the record, flags, archive state and holds stay, `thread resume` brings it back. Busy threads (including background work), shells and threads with pending in-session wake-ups are never stopped",
		usage:    "sesh idle-stop <set|preview>",
		examples: []string{"sesh idle-stop preview", "sesh idle-stop set --never --id 1a2b3c4d"},
	},
	"idle-stop set": {
		summary:  "set a thread's own idle-stop override: --never exempts it, --after <duration> replaces the machine's limit for it (and applies even where the machine has none), --inherit drops the override (the thread then uses the machine limit: [idle_stop] flagged_after while it is flagged, when set, otherwise after); current thread inferred when no --id",
		usage:    "sesh idle-stop set (--never|--after <duration>|--inherit) [--id <id>] [--machine <m>]",
		examples: []string{"sesh idle-stop set --never", "sesh idle-stop set --after 72h --id 1a2b3c4d", "sesh idle-stop set --inherit --id 1a2b3c4d"},
	},
	"idle-stop preview": {
		summary:  "what the idle-stop sweep would decide right now for each live thread on the machine: STOP with the idle time and limit, or keep with the reason (busy, under the limit, override never, wake-ups pending, …)",
		usage:    "sesh idle-stop preview [--json] [--machine <m>]",
		examples: []string{"sesh idle-stop preview", "sesh idle-stop preview --machine ideapad --json"},
	},
	"meta": {
		summary:  "arbitrary per-thread key/value metadata (set | get | unset | list); feeds the TUI's meta.<key> predicates",
		usage:    "sesh meta <set|get|unset|list> [--id <id>]",
		examples: []string{"sesh meta set priority high", "sesh meta list"},
	},
	"meta set": {
		summary:  "set a per-thread metadata key to a value (an empty value is `meta unset`); current thread inferred when no --id",
		usage:    "sesh meta set <key> <value> [--id <id>] [--machine <m>]",
		examples: []string{"sesh meta set priority high", "sesh meta set priority high --id 1a2b3c4d"},
	},
	"meta get": {
		summary:  "print a per-thread metadata value; a missing key is a loud error (a typo must not read as empty)",
		usage:    "sesh meta get <key> [--id <id>] [--machine <m>]",
		examples: []string{"sesh meta get priority"},
	},
	"meta unset": {
		summary:  "remove a per-thread metadata key",
		usage:    "sesh meta unset <key> [--id <id>] [--machine <m>]",
		examples: []string{"sesh meta unset priority"},
	},
	"meta list": {
		summary:  "list all per-thread metadata key=value pairs",
		usage:    "sesh meta list [--id <id>] [--machine <m>]",
		examples: []string{"sesh meta list", "sesh meta list --id 1a2b3c4d"},
	},

	"model": {
		summary:  "per-harness DEFAULT models: the `model` key of [spawn.<agent>] in the daemon's config.toml, given to (and recorded on) a thread created without --model",
		usage:    "sesh model <list|defaults|set-default|unset-default>",
		examples: []string{"sesh model list --agent claude", "sesh model defaults", "sesh model set-default --agent claude --model opus"},
	},
	"model list": {
		summary:  "list the models a harness reports it can use on the target machine (claude: its SDK initialize handshake; codex: `codex debug models`; pi/mypi: `--list-models`); the daemon reuses an answer for 5 minutes",
		usage:    "sesh model list --agent <a> [--refresh] [--json] [--machine <m>]",
		examples: []string{"sesh model list --agent claude", "sesh model list --agent pi --machine macstudio --json"},
	},
	"model defaults": {
		summary:  "print every agent's configured default model ('-' = none: the harness picks its own) and the config.toml it lives in",
		usage:    "sesh model defaults [--json] [--machine <m>]",
		examples: []string{"sesh model defaults", "sesh model defaults --machine macstudio --json"},
	},
	"model set-default": {
		summary:  "set an agent's default model in config.toml: edits only that key, keeps every comment, and writes THROUGH a symlinked config.toml; applies to the next thread created, no daemon restart",
		usage:    "sesh model set-default --agent <a> --model <m> [--json] [--machine <m>]",
		examples: []string{"sesh model set-default --agent claude --model opus", "sesh model set-default --agent pi --model anthropic/claude-haiku-4-5"},
	},
	"model unset-default": {
		summary:  "remove an agent's default model from config.toml (new threads then get the harness's own default and record none)",
		usage:    "sesh model unset-default --agent <a> [--json] [--machine <m>]",
		examples: []string{"sesh model unset-default --agent codex"},
	},

	"hooks": {
		summary:  "manage the [[hooks]] event hooks (list | enable | disable | test); definitions live in config.toml",
		usage:    "sesh hooks <list|enable|disable|test>",
		examples: []string{"sesh hooks list", "sesh hooks test --name notify-done"},
	},
	"hooks list": {
		summary:  "list configured event hooks with their event, edge, enabled/disabled state, and command",
		usage:    "sesh hooks list [--machine <m>] [--json]",
		examples: []string{"sesh hooks list", "sesh hooks list --json"},
	},
	"hooks enable": {
		summary:  "enable a configured hook by name",
		usage:    "sesh hooks enable --name <name> [--machine <m>]",
		examples: []string{"sesh hooks enable --name notify-done"},
	},
	"hooks disable": {
		summary:  "disable (mute) a configured hook by name",
		usage:    "sesh hooks disable --name <name> [--machine <m>]",
		examples: []string{"sesh hooks disable --name notify-done"},
	},
	"hooks test": {
		summary:  "run a hook synchronously to verify the whole chain end to end (optionally using a real thread's snapshot for the event)",
		usage:    "sesh hooks test --name <name> [--thread <id>] [--machine <m>]",
		examples: []string{"sesh hooks test --name notify-done", "sesh hooks test --name notify-done --thread 1a2b3c4d"},
	},

	"master": {
		summary:  "mycockpit, the cross-machine cockpit — one window per machine, each an auto-reconnecting attach into that machine's work server (up | window | attach | down | ensure | watchers). NOT --machine routable",
		usage:    "sesh master <up|window|attach|down|ensure|watchers>",
		examples: []string{"sesh master up --tmux-conf ~/.sesh/myrig/tmux.master.conf", "sesh master attach"},
	},
	"master up": {
		summary:  "build the master server (one window per machine, each running the per-window supervisor); loudly refuses if already up",
		usage:    "sesh master up [--machines <m1,m2,…>] [--tmux-conf <file>]",
		examples: []string{"sesh master up", "sesh master up --machines self,macbook --tmux-conf ~/.sesh/myrig/tmux.master.conf"},
	},
	"master window": {
		summary:  "the per-window supervisor: attach into a machine's work server and self-heal with backoff on every drop (never returns)",
		usage:    "sesh master window <machine>",
		examples: []string{"sesh master window macbook"},
	},
	"master attach": {
		summary:  "attach this terminal to the master server (replaces the process)",
		usage:    "sesh master attach",
		examples: []string{"sesh master attach"},
	},
	"master down": {
		summary:  "tear the master server down (idempotent: already-down is not an error)",
		usage:    "sesh master down",
		examples: []string{"sesh master down"},
	},
	"master ensure": {
		summary:  "converge the master to one window per machine: build it if down, else (re)create only missing windows (the prefix+R recovery)",
		usage:    "sesh master ensure [--machines <m1,m2,…>] [--tmux-conf <file>]",
		examples: []string{"sesh master ensure", "sesh master ensure --machines self,macbook"},
	},
	"master watchers": {
		summary:  "list the origin machines whose cockpit currently has a live window-attach into THIS machine's work server (who is watching me)",
		usage:    "sesh master watchers [--json]",
		examples: []string{"sesh master watchers", "sesh master watchers --json"},
	},

	"peer": {
		summary:  "local mesh registry of remote machines (add | list | remove). NOT --machine routable",
		usage:    "sesh peer <add|list|remove>",
		examples: []string{"sesh peer add --machine macbook --ssh lukas@macbook --home /Users/lukas/.sesh", "sesh peer list"},
	},
	"peer add": {
		summary:  "register a remote machine; an --api-addr (with a token) opts the peer into HTTP transport, otherwise ssh",
		usage:    "sesh peer add --machine <m> --ssh <user@host> --home <remote-home> [--port <p>] [--binary <path>] [--tmux-socket <name>] [--codex-home <dir>] [--api-addr <host:port> (--api-token <t>|--api-token-file <file>)]",
		examples: []string{"sesh peer add --machine macbook --ssh lukas@macbook --home /Users/lukas/.sesh --tmux-socket mytmux", "sesh peer add --machine work --ssh lukas@work --home ~/.sesh --api-addr 100.x.y.z:7070 --api-token-file ~/.sesh/token"},
	},
	"peer list": {
		summary:  "list registered peers (machine, transport, ssh/api target, home)",
		usage:    "sesh peer list",
		examples: []string{"sesh peer list"},
	},
	"peer remove": {
		summary:  "drop a peer from the local mesh registry (unknown name is a loud error)",
		usage:    "sesh peer remove --machine <m>",
		examples: []string{"sesh peer remove --machine macbook"},
	},

	"help-tree": {
		summary:  "print the whole command surface as an indented tree (every command + subcommand with a one-line summary). NOT --machine routable",
		usage:    "sesh help-tree",
		examples: []string{"sesh help-tree"},
	},

	"matrix": {
		summary:  "report the feature-matrix state from the last conformance run's artifact (grid | skips); does NOT run tests. NOT --machine routable",
		usage:    "sesh matrix <grid|skips> [--artifact <path>] [--json]",
		examples: []string{"sesh matrix grid", "sesh matrix skips --json"},
	},
	"matrix grid": {
		summary:  "render the feature-matrix grid (exit non-zero unless all-green)",
		usage:    "sesh matrix grid [--artifact <path>] [--json]",
		examples: []string{"sesh matrix grid", "sesh matrix grid --json"},
	},
	"matrix skips": {
		summary:  "list the skipped (NOT IMPLEMENTED) matrix cells with their reasons",
		usage:    "sesh matrix skips [--artifact <path>] [--json]",
		examples: []string{"sesh matrix skips"},
	},
}

// topLevelCommands is the dispatched command set (mirrors main.go's switch). The
// meta-test asserts every one has a help entry — the "no silent gap" guard.
var topLevelCommands = []string{
	"matrix", "daemon", "tmux", "shell", "thread", "resume", "ticket", "schedule", "blob", "fs", "host-cmd", "tui", "info",
	"whoami", "delegate", "context", "env", "idle-stop", "meta", "model", "backup", "restore", "copy", "tail", "transcript",
	"subscribe", "unsubscribe", "subscriptions", "await", "hooks", "import",
	"doctor", "cwd-label", "mesh", "master", "peer", "help-tree",
}

// resolveHelpRequest reports whether args (os.Args[1:]) is a help request and, if so,
// the command path to describe. Forms: `sesh help [cmd [sub]]`, `sesh -h|--help`, and
// `sesh <cmd> [sub] --help|-h` (the leading non-flag words are the path).
func resolveHelpRequest(args []string) ([]string, bool) {
	if len(args) == 0 {
		return nil, false
	}
	switch args[0] {
	case "help":
		return leadingWords(args[1:]), true
	case "-h", "--help":
		return nil, true
	}
	for _, a := range args {
		if a == "-h" || a == "--help" {
			return leadingWords(args), true
		}
	}
	return nil, false
}

// leadingWords returns the leading non-flag tokens (the command path) of args.
func leadingWords(args []string) []string {
	var out []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			break
		}
		out = append(out, a)
	}
	return out
}

// printCommandHelp writes the help for a command path to stdout.
func printCommandHelp(path []string) { fmt.Print(renderHelp(path)) }

// printGroupHelp prints the full help for a command group (e.g. "thread") to stdout
// and returns nil. It is what a bare group command (`sesh thread`, no subcommand)
// runs instead of a confusing partial usage line — the user/agent sees the COMPLETE
// subcommand list, usage, and examples, exactly as `sesh thread --help` would.
func printGroupHelp(path ...string) error {
	printCommandHelp(path)
	return nil
}

// renderHelp returns the help text for a command path ([] = the root overview).
func renderHelp(path []string) string {
	key := strings.Join(path, " ")
	if key == "" {
		return renderRootHelp()
	}
	h, ok := helpRegistry[key]
	if !ok {
		return fmt.Sprintf("sesh: no help for %q\n\n%s", key, renderRootHelp())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "sesh %s — %s\n\n", key, h.summary)
	fmt.Fprintf(&b, "usage: %s\n", h.usage)
	if fd := flagDocs[key]; len(fd) > 0 {
		b.WriteString("\nflags:\n")
		for _, f := range fd {
			desc := f.desc
			// The available column names are programmatic — keep --help in sync with
			// the actual column set rather than a hand-copied list.
			if key == "tui" && f.name == "--columns" {
				desc += " (available: " + strings.Join(tui.ValidColumnNames(), ", ") + ")"
			}
			fmt.Fprintf(&b, "  %-18s %s\n", f.name, desc)
		}
	}
	if h.long != "" {
		fmt.Fprintf(&b, "\n%s\n", h.long)
	}
	if children := helpChildren(key); len(children) > 0 {
		b.WriteString("\nsubcommands:\n")
		for _, c := range children {
			fmt.Fprintf(&b, "  %-16s %s\n", lastWord(c), helpRegistry[c].summary)
		}
	}
	if len(h.examples) > 0 {
		b.WriteString("\nexamples:\n")
		for _, e := range h.examples {
			fmt.Fprintf(&b, "  %s\n", e)
		}
	}
	if !strings.Contains(key, " ") && isRoutable(key) && !hasFlagDoc(key, "--machine") {
		// Only when the flags section didn't already explain --machine for this command.
		b.WriteString("\nglobal: --machine <m> routes the command to remote machine <m>.\n")
	}
	return b.String()
}

// hasFlagDoc reports whether key documents the named flag (so renderHelp can avoid
// repeating the --machine routing note when it's already a listed flag).
func hasFlagDoc(key, name string) bool {
	for _, f := range flagDocs[key] {
		if f.name == name {
			return true
		}
	}
	return false
}

// renderRootHelp is the top-level overview: every top-level command + summary.
func renderRootHelp() string {
	var b strings.Builder
	b.WriteString("sesh — multi-machine coding-agent session management\n\n")
	b.WriteString("usage: sesh <command> [args]\n")
	b.WriteString("       sesh <command> --help        help for a command\n")
	b.WriteString("       sesh help <command> [sub]    same\n\n")
	b.WriteString("commands:\n")
	names := append([]string(nil), topLevelCommands...)
	sort.Strings(names)
	for _, n := range names {
		if h, ok := helpRegistry[n]; ok {
			fmt.Fprintf(&b, "  %-13s %s\n", n, firstClause(h.summary))
		}
	}
	b.WriteString("\nglobal:\n  --machine <m>   route a command to remote machine <m> (most commands; not peer/matrix/master)\n")
	return b.String()
}

// renderHelpTree renders the whole command surface as an indented tree — every
// top-level command with its subcommands nested beneath it, each with a one-line
// summary. It is the `sesh help-tree` output (a `my --help-tree` analogue): a single
// glance at everything the CLI can do.
func renderHelpTree() string {
	var b strings.Builder
	b.WriteString("sesh — multi-machine coding-agent session management\n\n")
	b.WriteString("sesh\n")
	names := append([]string(nil), topLevelCommands...)
	sort.Strings(names)
	for i, n := range names {
		lastTop := i == len(names)-1
		h, ok := helpRegistry[n]
		if !ok {
			continue
		}
		topConn := "├──"
		if lastTop {
			topConn = "└──"
		}
		fmt.Fprintf(&b, "%s %-15s %s\n", topConn, n, firstClause(h.summary))
		children := helpChildren(n)
		for j, c := range children {
			lastChild := j == len(children)-1
			// The vertical guide under this top-level command continues only while
			// it is not the last top-level entry.
			guide := "│  "
			if lastTop {
				guide = "   "
			}
			childConn := "├──"
			if lastChild {
				childConn = "└──"
			}
			fmt.Fprintf(&b, "%s%s %-12s %s\n", guide, childConn, lastWord(c), firstClause(helpRegistry[c].summary))
		}
	}
	return b.String()
}

// helpChildren returns the immediate sub-paths of key, sorted.
func helpChildren(key string) []string {
	prefix := key + " "
	var out []string
	for k := range helpRegistry {
		if strings.HasPrefix(k, prefix) && !strings.Contains(k[len(prefix):], " ") {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func lastWord(s string) string {
	if i := strings.LastIndex(s, " "); i >= 0 {
		return s[i+1:]
	}
	return s
}

// firstClause trims a summary to its first parenthetical/semicolon clause for the
// compact root listing.
func firstClause(s string) string {
	if i := strings.IndexAny(s, "(;—"); i > 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

// isRoutable mirrors route.go's routableSubcommand for the help footer.
func isRoutable(cmd string) bool {
	switch cmd {
	case "peer", "matrix", "master", "help", "help-tree", "-h", "--help":
		return false
	}
	return true
}

// heldBackgroundSessionHelp is the long help both revive verbs carry (sesh#16). A
// claude conversation owned by a background session cannot be resumed, and the
// symptom — a thread that simply will not come back — reads as a sesh bug, so the
// help says plainly what is holding it and how to see it coming.
const heldBackgroundSessionHelp = "A CLAUDE CONVERSATION CAN BE OWNED BY A BACKGROUND SESSION, and while it is, " +
	"claude refuses to `--resume` it, so the thread cannot be revived. The usual way in is pressing ← TWICE on an " +
	"empty claude prompt: that opens claude's agents view, which moves the conversation into a background session " +
	"(a `continued-in` record in the old transcript; the pane becomes the agents view). Nothing is typed, so nothing " +
	"is in any history — it is an easy slip where ← also means fold (the sesh TUI) or go-left-to-the-sidebar. sesh " +
	"now launches every claude pane with CLAUDE_CODE_DISABLE_AGENT_VIEW=1, so ← ← does nothing there (subagents and " +
	"background shells are unaffected); `claude --bg` started by hand can still produce a hold. sesh follows a " +
	"thread's session FORWARD through the `continued-in` chain — it must, or a revive would resume a frozen " +
	"transcript — so the session it tries to resume is exactly the held one. A revive that fails names the holder, " +
	"its state and every remedy: `claude attach <id>` opens it here without stopping it, `claude stop <id>` releases " +
	"it (the conversation is KEPT), and --force does the stop and then a real resume, reporting which session it " +
	"stopped. --force is never implied — stopping a holder whose state is \"working\" interrupts a turn running right " +
	"now, so neither the TUI's revive nor a scheduled one ever forces. `sesh doctor` reports every thread whose " +
	"conversation a background session owns, so the state is visible before a revive meets it. NB `sesh thread stop` " +
	"(the TUI's `x`) does NOT create a background session — measured, including mid-tool."
