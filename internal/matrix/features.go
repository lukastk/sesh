package matrix

// This file is the canonical registration of the sesh v2 conformance feature
// set, transcribed from _dev/PLAN.md. Registering here (rather than in a test
// file) means both `go test` and the `sesh matrix` CLI see the same grid.
//
// NOTE on N/A: AGENTS.md requires every N/A to carry a justification Lukas has
// signed off. None are asserted yet. In particular, the PLAN flags pi headless
// (`thread.new.headless`, `thread.send.headless`) as a *candidate* N/A pending
// confirmation that pi has no headless mode — those cells are left as ordinary
// expected cells (they will start as Skip) until Lukas signs off the N/A. This
// is the honest default: a pending decision is a yellow Skip, not a silent drop.

func init() {
	agentic := AllAgents // {claude, codex, pi}
	bothLoc := AllLocalities

	// ---- tmux layer (agent-agnostic) ----
	Register(Feature{
		ID:          "thread.mcp-arg",
		Description: "per-thread MCP arguments: `thread new --mcp-arg <server>=<arg>` and `thread mcp-arg set|unset|list` store them on the record; the owner appends them to the harness's global entry at spawn, resume and every headless turn, through the harness's own mechanism (claude --mcp-config, codex -c, pi --sesh-mcp-args), so the REAL agent starts the REAL server process with those argv elements; a fork inherits none; routed with --machine",
		Localities:  bothLoc,
		Agents:      agentic,
	})
	Register(Feature{
		ID:          "thread.mcp-tool",
		Description: "a thread's MCP server is usable: a REAL agent calls a REAL tool of the server its arguments reached, in a headless turn and in a headed pane, and the server records the call and the argv of the process that took it",
		Localities:  bothLoc,
		Agents:      agentic,
	})
	Register(Feature{
		ID:          "thread.mcp-list-changed",
		Description: "a server that lists no tools at start recovers in that process: after notifications/tools/list_changed a headed agent calls the tool without restarting; a pi headless turn waits for the tools and calls one, and exits non-zero with the reason if they never come",
		Localities:  bothLoc,
		Agents:      agentic,
	})
	Register(Feature{
		ID:          "thread.await-turn-failure",
		Description: "a failed headless turn is loud where a caller polling await looks: await straight after the send waits for the turn, exits non-zero and carries turn_error in --json; status, info and headless-reply say so, also after a daemon restart; the next good turn clears it",
		Localities:  bothLoc,
		Agents:      agentic,
	})
	Register(Feature{
		ID:          "tmux.current",
		Description: "resolve the calling terminal's locator + owning thread id",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "tmux.info",
		Description: "JSONL walk of sessions/windows/panes across machines; --machine/--session; each session also reports its START directory (`session_path`) — the only honest 'where does this session live' signal tmux exposes, which does NOT drift when a pane cds away",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "tmux.create-session",
		Description: "create a tmux session on the mytmux socket",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "tmux.status-options",
		Description: "the owning daemon stamps every @sesh-thread-id-marked pane with its record fields as tmux PANE user options (@sesh-name/-agent/-tags/-archived/-flagged/-flag-disabled), current within a maintainer tick after rename/tag/flag/archive and cleared when the pane is unstamped — so a status-line format renders the thread row with lookups alone, no `#()` shell per redraw (the termux ssh-agent leak, H108)",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "tmux.kill-session",
		Description: "kill one session by name on the work server (routed); non-existent session is loud — the mechanism behind myrig's kill-empty-sessions cleanup",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "tmux.create-pane",
		Description: "create a pane within a session",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "tmux.nav",
		Description: "the nav primitive: outer switch + inner switch-client + detached-pane kick (Local is trivial)",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "tmux.stage-file",
		Description: "copy a local file to a machine, return the staged remote path",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "tmux.send-text",
		Description: "paste/send text into a pane at the cursor",
		Localities:  bothLoc,
	})

	// ---- thread layer (full (L,R) x (c,co,pi) unless N/A) ----
	Register(Feature{
		ID:          "thread.new.headed",
		Description: "spawn a headed thread (visible pane); codex can't pre-assign a session id",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.default-agent",
		Description: "[defaults] agent: thread new may omit --agent and the OWNER daemon spawns the configured real harness; an explicit --agent overrides it; unset/invalid policy refuses loudly; routed creation uses the target owner's policy",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.set-model",
		Description: "`thread set-model --model|--clear`: change only the REGISTERED model — the live agent keeps its process and launch model, the next resume launches on the new one; --clear removes it; a thread that runs no agent refuses; routed",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.switch-model",
		Description: "`thread switch-model --id --model`: registered AND live model, session-only per harness — claude's pane restarts IN PLACE (same pane, new process on --model, conversation remembered, next turn on the new model), codex switches by /model (same process, its confirmation, next turn_context), pi over pi-rpc-socket (same process, live model + model_change); mid-turn refused without --force; no live agent = record only; --id never inferred; routed",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.observed-model",
		Description: "the OWNER reads the model a thread's transcript says it last ran on (claude assistant message.model, codex turn_context, pi model_change/assistant) and carries it as observed_model on status, grid rows (the TUI MODEL column) and info; derived from the harness's records, not the thread record (a one-turn --model override moves it, not Thread.Model); nothing before the first turn; a settled archived thread is not observed; routed",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.context",
		Description: "a thread's custom CONTEXT (`context set|show|clear`, owner-stored, ≤8000 bytes) reaches its LIVE agent from the agent's own hooks: set while the pane runs, the next prompt's reply follows it (claude/codex UserPromptSubmit additionalContext, pi's system-prompt section; claude also holds it as a per-thread instruction file); injected ONCE per version per session (transcript evidence), a change re-injects and the reply follows the new version, a clear tells the agent it no longer applies; context_hash on the row; routed",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.context-headless",
		Description: "a thread's custom context reaches HEADLESS turns — each a fresh agent process resuming the conversation (claude/codex SessionStart(resume) + UserPromptSubmit hooks via sesh's launch args, pi's extension in --print): the reply follows it, one injection per version across turns, a change reaches the next turn; routed",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.context-rewind",
		Description: "a thread's context survives a REWIND of the real TUI: context set, thread restarted, conversation rewound to before an earlier prompt with the harness's own command, and the next reply still follows the context (claude: its context file, which a rewind cannot remove; codex: re-sent at the SessionStart(resume) a rewind fires); pi rebuilds its prompt every turn and has no equivalent loss, so it is not an axis; routed",
		Agents:      []Agent{Claude, Codex},
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.context-compact",
		Description: "a context change made while a thread is idle survives a real COMPACTION before the next prompt: the transcript records the new version after the compaction and the reply follows it (claude reloads its context file, codex gets it at SessionStart(compact), pi at its next turn); on claude the owner's context file follows set and clear and goes with the thread; routed",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "context.guards",
		Description: "the OWNER refuses a context no harness could receive whole (> 8000 bytes; nothing stored) or no agent could receive at all (virtual/shell threads), a blank text as a silent clear, and a conditional write (--expect-hash, `none`) whose version moved; the same text again is unchanged; routed",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "context.edit",
		Description: "`sesh context edit` opens the current context in $EDITOR, saves the edited file (minus the editor's trailing newline) conditionally on the opened version, reports an unchanged save, and removes the context when the file is emptied; local (the editor runs on the caller — an http-routed --machine does the same)",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "thread.env",
		Description: "a thread's environment VARIABLES (`thread new --env`, `env set|unset`) reach its agent's shell commands: set at spawn, the agent's own shell tool sees them; changed while the pane runs, claude's next command (FileChanged hook), pi's next turn (extension, process.env) and codex's next command (the shell's startup sources the env file) see additions, changes and removals in the SAME process and the owner answers `live`; where the shell does not source it, a running codex is unchanged and the owner truthfully answers `restart-required`; neither the variables nor the env file's path reach the tmux SESSION environment; env_count on the row; routed",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.env-zshenv",
		Description: "a thread's value beats the same name exported by the user's ~/.zshenv, which pi and codex re-read for every command and a headless turn re-reads before the agent starts: at launch, after a live change, and in a headless turn, on every harness (needs the machine's shell startup to source $SESH_THREAD_ENV_FILE); routed",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.env-restart",
		Description: "`thread restart` replaces the running agent in the SAME pane with a new process on the same conversation, delivering the thread's current variables with removals gone (codex included): before any prompt (nothing to resume: a fresh launch) and after turns (the model still recalls a planted word); a thread with no running agent is refused; routed",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.env-headless",
		Description: "a thread's environment variables reach HEADLESS turns, each a fresh agent process: the turn's shell sees them, and a change or removal reaches the next turn; routed",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "env.inherit",
		Description: "a new thread inherits its parent's variables, a fork its source's, and a `delegate` worker its calling thread's: a copy, changed independently afterwards; --env wins over an inherited value and --no-inherit-env opts out; routed",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "env.guards",
		Description: "the OWNER refuses names that are not shell variables, that sesh sets (SESH_*, TMUX) or that zsh reserves (an assignment could abort the sourced file), threads with no agent, unsetting a name the thread lacks, more than 64 KiB, and a conditional write whose version moved; the same value again is unchanged; `env show` masks values unless --reveal, in --json too; values stay out of sesh.db and off peers, in 0600 files, and go with the thread; routed",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "env.edit",
		Description: "`sesh env edit` opens the variables as KEY=VALUE lines in $EDITOR, saves the edited set conditionally on the opened version, reports an unchanged save, removes what was deleted, and clears them when the file is emptied; local (the editor runs on the caller — an http-routed --machine does the same)",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "config.local",
		Description: "<SESH_HOME>/config.local.toml overlays config.toml on the OWNER daemon (tables merge key by key; any other value, arrays included, is replaced): start-time policy ([defaults] agent), per-creation policy ([spawn.<agent>] model, merged) and set-default refusing a key the overlay shadows, config.toml untouched; routed",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "model.list",
		Description: "`model list --agent <a>`: the models the REAL harness on the owning machine reports it can use (claude's SDK initialize handshake, `codex debug models` visibility=list, `pi --list-models`), never a sesh-kept list; claude's \"default\" pseudo-entry becomes harness_default; reused for 5 min until --refresh; unknown agent loud; routed = the peer's harness",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "model.default",
		Description: "per-harness DEFAULT model ([spawn.<agent>] model in the OWNER daemon's config.toml): `model set-default`/`unset-default` edit only that key, keep comments and write THROUGH a symlinked config.toml; a thread created without --model records the default and the real agent runs with it; explicit --model wins; a hand edit applies with no restart; routed = the peer's config",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.new.headless",
		Description: "spawn a thread with NO pane (a durable conversation, idle until revived or sent a turn) — no tmux session exists, state is the unified idle",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.parent",
		Description: "parent/child threads: new --parent (default: the current thread via inference; --no-parent = root), reparent --parent/--root with existence + cycle guards",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.info",
		Description: "sesh info [id|prefix]: describe one thread; with no arg the CURRENT thread is inferred (explicit > the calling pane's @sesh-thread-id marker > $SESH_THREAD_ID > loud) and the answer reports its PROVENANCE (source pane|env|explicit + verified). An env-derived id has no pane to confirm it, so it is announced as unverified and REFUSED when the named thread's cwd is unrelated to the caller's (--allow-unverified overrides)",
		Localities:  bothLoc,
	})
	// LOCAL-only by design (the thread.placement precedent): whoami reports who
	// the CALLING process is, so the question has no remote form. Routing it
	// would make a peer read its OWN pane and environment and answer
	// confidently about another machine — the exact failure mode the verb
	// exists to prevent — so `--machine` is a loud refusal, and the cell
	// asserts that refusal rather than leaving the axis untested.
	// LOCAL-only for the same reason as thread.whoami: "who is THIS process" has
	// no remote form. PER-AGENT axes on purpose — the turn environment is built
	// once for all three agents, but whether an agent runs a shell command as a
	// DESCENDANT of its turn process (rather than handing it to a machine-global
	// helper) is per-agent, and ancestry is the whole mechanism. That is the H93
	// lesson: the delivery is agent-independent, the thing it depends on is not.
	Register(Feature{
		ID:          "thread.turn-identity",
		Description: "a daemon-launched HEADLESS worker obtains its own verified identity: `sesh whoami` inside a `schedule spawn --headless` run (or any send-headless turn) prints that thread's uuid and exits 0, reported as source=turn/verified=true, because the daemon remembers the turn's root pid and confirms by process ancestry (GET /v1/threads/turn-identity, schema 50). Nothing is inheritable: at the same moment, with the same turn live, a process OUTSIDE the turn's process tree carrying the same $SESH_THREAD_ID is still refused, and a decoy thread in the same directory rules out a cwd/recency guess. $SESH_BIN is injected into the turn env so the worker asks the sesh that launched it",
		Agents:      AllAgents,
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "thread.whoami",
		Description: "sesh whoami: the default-safe twin of `sesh info` — prints the current thread's uuid ONLY when the identity is VERIFIED and exits NON-ZERO otherwise, so `TID=$(sesh whoami) || exit 1` is safe by construction. Verified means the calling pane's @sesh-thread-id marker, or (schema 50) the agent HARNESS's own session id matched against the thread the daemon recorded it against — accepted only with cwd corroboration AND a live pane, which is what identifies a REPARENTED agent whose tool calls reach neither its pane nor its pane's pid. Four distinct refusals: an inherited $SESH_THREAD_ID contradicted by the calling directory, an UNCONTRADICTED but still unverified one (absence of contradiction is not evidence — the residual `info` exits 0 on), a harness session naming a thread in an unrelated directory, and nothing resolved — which says UNRESOLVED rather than \"you are not a thread\" and ends with the one live thread registered in this exact directory as a LEAD to confirm, never an answer. --allow-unverified downgrades the gate; not routable",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "thread.stop",
		Description: "end a thread's runtime (agent + session) but KEEP the record (idle, revivable)",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	// H13: a tmux session may host MANY threads (runtime identity is the pane's
	// marker). Placement/sharing cells are agent-agnostic tmux topology and
	// LOCAL-only by design (per-server pane ids — the thread.adopt precedent).
	Register(Feature{
		ID:          "thread.placement",
		Description: "spawn a thread INTO an existing session (--into-session = own window) or window (--into-window = split): many threads per session",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "thread.placement-pane",
		Description: "--into-pane register-then-exec: bind a thread to an EXISTING shell pane (record + marker + returned launch command; daemon does NOT spawn), then the agent runs in place",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "thread.stop-shared",
		Description: "stop kills only the thread's PANE, not its session — a sibling thread sharing the session survives (KillSession would take both)",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "thread.adopt-shared",
		Description: "adopt a 2nd agent into a session that already hosts a managed thread — both coexist (the dropped UNIQUE(session_name) constraint); same-pane re-adopt is a clean 409",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "thread.send.headful",
		Description: "send a message into a live conversation (Pi RPC, other agents terminal paste)",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.pi-rpc-send",
		Description: "Pi socket delivery preserves an attached editor draft, steers mid-tool, never falls back to paste; explicit commands report real outcomes",
		Agents:      []Agent{Pi}, Localities: bothLoc,
	})
	Register(Feature{
		ID:          "thread.send.headless",
		Description: "run a turn on an IDLE thread (headless-born or previously-headed — headless is runtime, not a mode): working while in flight, idle after, reply captured; a LIVE pane refuses the turn loudly (would fork the conversation)",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.list",
		Description: "mesh-replicated cross-machine thread list (agent-agnostic)",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.list-all",
		Description: "daemon-side mesh fan-out (ssh transport): GET /v1/threads?all-machines aggregates this machine + every peer",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "thread.list-all.http",
		Description: "thread.list-all's SSH↔HTTP twin: the live fan-out reaches the peer over its TCP API (http transport) instead of ssh-exec",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "thread.grid",
		Description: "live status grid: every thread with its real activity/attachment, concurrently; remote = mesh fan-out over ssh (the TUI's data source)",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.grid.http",
		Description: "thread.grid's SSH↔HTTP twin (remote only): the live fan-out grid reaches the peer over its TCP API (http transport)",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "thread.snapshot",
		Description: "GET /v1/snapshot: each thread's live state from the background maintainer — an O(1) read (no on-demand probe), tracks waiting<->working (see _dev/MESH.md L1)",
		Agents:      agentic,
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "mesh.snapshot",
		Description: "GET /v1/mesh over the SSH transport: the background sync (L2) replicates each peer's snapshot into the local cache; the merged view is read locally with a peer's threads + live state",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "mesh.snapshot.http",
		Description: "mesh.snapshot's SSH↔HTTP parity twin: the SAME replication, but the peer is reached over its TCP API (HTTP transport) instead of ssh-exec — proves the http sync path works, not just ssh",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "mesh.delta-sync.http",
		Description: "delta sync over the TCP API (schema 41): steady-state sync rounds transfer ~empty deltas, a one-row change transfers ~one row (measured at the wire through a counting proxy between two REAL daemons), and the replicated set stays COMPLETE throughout — the transfer-layer replacement for the rejected archived-slim. HTTP-only by design: the ssh transport always full-fetches",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "mesh.partial-delta.http",
		Description: "partial deltas over the TCP API (schema 78): a field change on a thread the peer already holds crosses the wire as a patch of the changed fields, not as a row; a change back to a zero value crosses as an explicit unset; a new thread crosses whole and a removal lands — observed through a recording proxy between REAL daemons, with the replicated set equal to the owner's full snapshot after every step. The same run covers both mixed-version directions: a consumer whose owner never sees `partial` (new client, old server) and a consumer that asks with `since` alone (old client, new server). HTTP-only by design: the ssh transport always full-fetches",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "mesh.long-poll.http",
		Description: "long-polling over the TCP API (schema 79): a syncer holds its request at a quiet peer instead of asking every second — a fraction of the exchanges, with the copy's freshness still advancing every second from the held request's heartbeat — and a change arrives as the answer to a request that was already waiting. Observed through a streaming tap between REAL daemons. The same run covers both mixed-version directions (a consumer whose peer never advertises long-polling is never sent `wait` and keeps one request per second; a request without `wait` is answered at once) and stopping a daemon with a request held (prompt, and noticed at once). HTTP-only by design: the ssh transport always full-fetches",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "mesh.offline-listing",
		Description: "offline browsing (SSH transport): a peer going down keeps its last-known threads listed (reachable=false, retained from cache), and a recovered peer refreshes to reachable",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "mesh.offline-listing.http",
		Description: "mesh.offline-listing's SSH↔HTTP parity twin: same offline-browsing guarantee with the peer reached over its TCP API — a downed HTTP peer stays listed and recovers",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "route.parity",
		Description: "`--machine` routing over the SSH transport: representative client-only ops (thread/ticket/tmux) routed to a peer land on the peer's daemon (carve-outs daemon-lifecycle/nav/stage-file stay ssh by design)",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "route.parity.http",
		Description: "route.parity's SSH↔HTTP twin: the SAME routed ops carried over the peer's TCP API (HTTP transport) instead of ssh-exec — proves `--machine` routing has http parity, not just ssh",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "thread.headful",
		Description: "revive an idle never-paned thread into a real tmux pane (== resume under the unified model; the verb is kept) — a real agent lands in a real pane resuming the conversation",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.headful-busy",
		Description: "promoting a headless thread mid-turn (a turn in flight) is rejected with a conflict — never spawn a pane that forks the conversation",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "tmux.nav-in-client",
		Description: "`tmux nav --in-client`: inside the work socket's tmux, navigating to a LOCAL session switches THIS client in place (no master); errors loudly for a remote target or off the work socket",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "tmux.nav-window",
		Description: "`tmux nav --thread <id>` lands on the WINDOW holding the thread's @sesh-thread-id pane (resolved on the owner's work server), not the session's last-active window — so entering a thread whose session has extra windows returns to the thread's own window; a session-level nav (no --thread) stays put",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "master.up",
		Description: "`sesh master up` builds the cross-machine cockpit: one window per machine (name == machine), each GENUINELY attached into that machine's work server (peer over a real ssh hop)",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "master.reconnect",
		Description: "the per-window supervisor self-heals: after the attach is dropped, it re-establishes — for both the local window and the ssh-localhost peer window (drop observed before heal)",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "master.holding",
		Description: "a master window for a machine with NO live threads falls back to a holding 'scratch' shell session (attaches + stays a work-server client) instead of looping on 'no sessions'",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "master.remote-work-context",
		Description: "an ssh master window targeting an EMPTY peer asks that peer's daemon to create the holding work server, so the server inherits the daemon/service context rather than ssh's session context",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "tmux.nav-attach",
		Description: "`tmux nav --attach` (Enter from a plain shell, no tmux) attaches the terminal to the thread — a real client lands on the target session",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "tmux.nav-in-client-multi",
		Description: "with MULTIPLE clients on one work-socket session, `nav --in-client` switches exactly the client the caller identifies (--client / the $SESH_NAV_CLIENT a popup keybinding bakes in); a carrier-less ambiguous call fails loudly moving NOBODY (ambient picks are arbitrary)",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "master.selfheal",
		Description: "the daemon's cockpit-convergence loop keeps one window per CONNECTED machine: a killed window comes back by itself (real ssh re-attach), an unreachable machine never gets a window forced, and a deliberately downed master stays down",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "master.ensure",
		Description: "`sesh master ensure` converges the master to one-window-per-machine: recreates ONLY missing machine windows (the prefix+K recovery) with a REAL re-attach, never touches existing windows, no-ops when complete, and builds the whole master when down",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "master.watchers",
		Description: "`sesh master watchers` lists the origin masters with a LIVE window-attach into this work server (marker liveness-checked against real clients) — present while a real ssh-attached master is up, gone after master down; powers 'send to my master' routing",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "tmux.nav-master-multi",
		Description: "with MULTIPLE clients on a machine's work server (the master's window supervisor + a direct attach), the master-path nav switches the MASTER WINDOW's client — recorded by the supervisor's attach marker — and never moves the direct attach (the old `list-clients | head -1` resolution moved the wrong client); peer = real ssh hop",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "tmux.master-current",
		Description: "`tmux master-current --origin X` resolves the thread a master window is CURRENTLY showing (the origin master's marker client's active-pane @sesh-thread-id on that machine's work server) — the data behind the TUI's async master prefix+s preselect; routed over the mesh and TRACKS the client across nav (not a stale snapshot)",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "tmux.nav-cycle-flagged",
		Description: "`tmux nav --cycle-flagged next|prev` (master prefix+, / prefix+.) steps a REAL cockpit through the flagged threads of the active view in the TUI's own order — wrapping, stepping over a flagged HEADLESS thread, starting from what the carrier client's master window shows even with a decoy client moving last on the peer, recording prefix+L's from-location — with EXACTLY ONE 'where am I' resolve per press (counted at the peer's binary, with a plain nav as the control); the two empty rings refuse loudly and distinctly and move nothing",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "tmux.nav-last",
		Description: "a cockpit-carried `tmux nav --to` records prefix+L's from-location from the CARRIER client's own master window (list-clients, not the ambient `display-message -c` read — #14), and `tmux nav --last` returns there; proved with a real carrier on `master` and a real DECOY client in a SECOND master-server session (window named after a real machine) switch-client'd LAST before every nav",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "tmux.nav-master-http",
		Description: "the master-path nav's INNER switch-client FOLLOWS the peer's transport: for an http peer (api_addr set) it is carried over the daemon's TCP API (POST /v1/tmux/nav) with NO ssh hop — proved by a deliberately broken ssh dest (http-only.invalid) + the switch still landing; ssh peers keep the (now connection-multiplexed) ssh inner switch",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "tmux.work-conf",
		Description: "SESH_TMUX_CONF: the WORK tmux server is started with `tmux -f <conf>` (carries sesh's own tmux UI, separate from the user's default ~/.tmux.conf) — proved by a sentinel option only that conf sets being live on the work socket",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "api.tcp-auth",
		Description: "the optional TCP API (mobile/remote) requires a bearer token — rejects missing/wrong (401), accepts correct (200), and refuses to start exposed without a token",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "api.tcp-parity",
		Description: "the TCP API has parity with the regular local router: a remote client drives every ordinary layer — thread, ticket, tmux, mesh, snapshot — over TCP+token; the generic /v1/route proxy remains Unix-only",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "api.browser-cors",
		Description: "the TCP listener defaults to no browser origins and grants exact-origin CORS only to a fixed browser/ticket route-method-header table; preflight alone is unauthenticated, actual operations remain bearer-authenticated, and generic route/runtime/legacy surfaces receive no grant",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "api.browser-ws",
		Description: "header-only minting of bounded 30-second single-use browser WebSocket tickets, strict query/thread/protocol/owner binding with use-time owner revalidation, plus live-v1 Pi RPC bridging to the owner-only .live.sock without legacy auto-subscribe",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "api.browser-hub.http",
		Description: "an explicitly enabled browser hub lists trusted HTTP-peer records, reads bounded owner-side native transcript windows for stopped threads, and routes only allowlisted canonical verbs/terminal WebSockets; peer credentials stay server-side and /v1/route remains Unix-only",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "api.browser-output-mappings",
		Description: "Sesh durably maps authoritative thread/native-session/publication keys to immutable managed artifacts with write-ahead crash repair, same-session target rotation, durable unavailable/expired tombstones, Unix-only producer mutations, and bounded authenticated owner-routed browser batch queries",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "api.browser-stored-history",
		Description: "owner-routed canonical stopped-Pi current-branch history invokes Pi's metadata-only session-history protocol with authoritative Sesh association, bounded argv/process/output, session-id verification, explicit old-Pi refusal, and no raw-history fallback",
		Agents:      []Agent{Pi},
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "api.browser-stored-artifacts",
		Description: "owner-routed canonical stopped-Pi artifact metadata and explicit inline-byte access invoke Pi's separate metadata-only artifact CLIs with authoritative thread/session/file association, whole-byte exit/count/digest validation, bounded subprocess/peer buffering, and no history-v1 change or arbitrary path surface",
		Agents:      []Agent{Pi},
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "api.browser-stored-input-media",
		Description: "owner-routed canonical stopped-Pi presentation, independent input-image metadata, and verified whole-byte reads require exact thread/native-session/image identity, preserve history v1, reject ranges, compute transport digests for legacy images, and perform no runtime initialization or retained-byte writes",
		Agents:      []Agent{Pi},
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "api.browser-stored-media-presentation-v2",
		Description: "owner-routed stopped-Pi media presentation invokes only pi.session-presentation version 2 with exact thread/native-session/file authority, preserves the input-only version-1 route, rejects unsupported or malformed owners distinctly, and never retries v1 or revives the runtime",
		Agents:      []Agent{Pi},
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "api.browser-live-input-media",
		Description: "the existing authenticated browser input-image GET/HEAD route selects only the native-owned HTTP-over-Unix bridge for active Pi runtimes, resolves exact marker target and listener generation server-side, independently buffers and verifies whole bytes, revalidates owner/session/runtime/marker authority, and never falls back to stopped files",
		Agents:      []Agent{Pi},
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "api.browser-transfers",
		Description: "bounded owner-routed durable attachment chunks, exact session/request leases through a Sesh-injected Pi inbox, Unix-only typed artifact publication, authenticated managed downloads, global durable-storage quotas, expiry cleanup, and no binary WebSocket or arbitrary path surface",
		Agents:      []Agent{Pi},
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "harness.mypi",
		Description: "mypi is a first-class harness: `--agent mypi` / `[defaults] agent = \"mypi\"` spawn, resume and run headless turns from the `mypi` executable on the owner daemon's PATH, with pi's conversation format, session store, RPC steering and native metadata CLIs, a live pane that stays headful under family-matched liveness, and a loud failure (never a fall back to pi) when the executable is absent",
		Agents:      []Agent{MyPi},
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "api.browser-display",
		Description: "the Sesh-owned basic display projection reads one owner-side native conversation file per harness into a common bounded item schema (stable ids, roles, text, flagged thinking, tool summaries, native timestamps) with an opaque two-direction cursor, source-file-bound cursor refusal, explicit coverage and a tail-derived turn status, for live, headless-idle and stopped threads, and never starts or signals an agent to serve the read",
		Agents:      []Agent{Claude, Codex, Pi, MyPi},
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "api.browser-send",
		Description: "owner-routed browser send and send_headless reuse the existing per-kind delivery paths (pi/mypi literal RPC steering; claude/codex guarded terminal paste with the typing guard never bypassed), answer with explicit sent/deferred/skipped_typing/refused_busy/refused_dead/uncertain outcomes, make a caller request_id replay return the recorded outcome instead of delivering twice, and refuse a live pane for a headless turn",
		Agents:      []Agent{Claude, Codex, Pi, MyPi},
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.resolve-pane",
		Description: "runtime pane resolution via the @sesh-thread-id pane user-option",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.capture",
		Description: "capture the live text of a thread's tmux pane (v1 pane-capture); dead thread = loud 409; routed cross-machine (pane resolved on the owner)",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.runtime-state",
		Description: "the two orthogonal state axes head(headful/headless) x busy(busy/idle) + attachment — all transitions, both directions (the v1 codex bug)",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.send-wait",
		Description: "send --wait / thread wait --until: server-owned bounded waits released by REAL turn boundaries, with a fail-fast stall guard when delivered input produces no state change (schema 43)",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	// (The 43-era thread.done-seen + thread.blocked features were REPLACED by
	// thread.flagged in 44 — ticket df4fb07a. Their overlays left the wire;
	// the blocked stall state lives on daemon-internally as a flag trigger
	// and the wait endpoint's settled condition.)
	Register(Feature{
		ID:          "thread.flagged",
		Description: "the flagged system (schema 44): stored needs-attention flag — auto-set on unattended turn ends (harness hooks: claude Stop, pi agent_settled, codex notify; heuristic edges only via [flags] opt-in) and question/approval stalls; NEVER auto-cleared; manual on/off/disable/enable (flag-on re-enables a disabled thread); flag_disabled suppresses auto-flags",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.state-authority",
		Description: "in-agent reporters (pi extension, claude hooks) override the content-diff busy heuristic; state_authority=reported|heuristic always visible; authority bounded by pane liveness (schema 43, _dev/STATE_AUTHORITY.md)",
		Agents:      agentic,
		Localities:  bothLoc,
		NA: []NAEntry{
			{Agent: Codex, Locality: Local, Reason: "codex has no in-agent hook surface for turn-start (its notify config reports only turn-end); one-directional authority is worse than the heuristic, so codex stays heuristic-only by design — Lukas 2026-07-23"},
			{Agent: Codex, Locality: Remote, Reason: "codex has no in-agent hook surface for turn-start (its notify config reports only turn-end); one-directional authority is worse than the heuristic, so codex stays heuristic-only by design — Lukas 2026-07-23"},
		},
	})
	Register(Feature{
		ID:          "thread.background-busy",
		Description: "background work counts as busy (schema 65, issue #24): an agent that ends its turn with background tasks in flight (claude: background shells, Monitors, subagents, reported by its Stop hook) stays busy, with the work visible as `background` on the snapshot/row/status, until a later turn end reports none; the stale-busy bound never drops it; in-session wake-ups are shown but are not busy",
		Agents:      agentic,
		Localities:  bothLoc,
		NA: []NAEntry{
			{Agent: Pi, Locality: Local, Reason: "pi (and mypi) have no background execution: the bash tool always waits for its command and no installed extension adds a background mode, so there is no in-flight background work to report — Lukas 2026-11-11 (issue #24)"},
			{Agent: Pi, Locality: Remote, Reason: "pi (and mypi) have no background execution: the bash tool always waits for its command and no installed extension adds a background mode, so there is no in-flight background work to report — Lukas 2026-11-11 (issue #24)"},
		},
	})
	Register(Feature{
		ID:          "thread.idle-stop",
		Description: "idle stop (schema 66, _dev/IDLE_STOP.md): the owning daemon stops a headful agent thread idle longer than [idle_stop] after — the real agent process dies, the record and its flags stay, the stop is recorded on it and cleared by `thread resume`; a thread with `idle-stop set --never` survives past the limit; `idle-stop preview` shows each verdict",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.rename",
		Description: "rename a thread (record only)",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.tag",
		Description: "add/remove tags on a thread",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.archive",
		Description: "archive/unarchive — park a thread, hidden from the active list, record kept; the gate (schema 57) refuses a thread that is still FLAGGED or still RUNNING, naming the unmet condition and its remedy (proved against a REAL live agent, and against the flag), stopping or unflagging it lets the same command through, and --force parks it as it is; un-archiving is never gated",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.delete",
		Description: "drop a record without touching the runtime (unlike kill); children are promoted to the deleted thread's parent (a parent id never dangles)",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "shell.lifecycle",
		Description: "shell threads: `shell new --cwd` records a tracked tmux SESSION (agent_kind shell) and starts it in that dir with the @sesh-shell-id session marker; head follows the SESSION (headful while it lives, headless once killed) and `thread resume` recreates it in the recorded cwd; `shell enter` is idempotent on (cwd, name) while a duplicate name in one cwd is refused; routed to the owner",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "shell.promote",
		Description: "shell threads: an untracked tmux session lists as `ghost` and `shell promote` adopts it in place (record minted, session marked, cwd taken from the session's START dir), after which it classifies as `shell`; a session hosting agent panes classifies `agent`; a marker whose record is gone classifies `stale`",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "shell.gates",
		Description: "shell threads have a RUNTIME but no CONVERSATION: fork/transcript/send-headless refuse loudly, while enter/send/capture/stop work; `thread send --pane` addresses a SPECIFIC pane of the session and lands nowhere else; stopping a shell whose session hosts other threads' agent panes refuses without --force",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.virtual",
		Description: "virtual threads: `thread new --virtual` records a pure grouping node (agent_kind virtual — no agent/pane/transcript) to parent threads under; grouping machinery (parent, reparent, hold inheritance) applies unchanged; every agent verb refuses loudly until realized",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.realize",
		Description: "thread realize: convert a virtual grouping thread IN PLACE into a real never-started headless thread (id/children/tags survive) — proven by a REAL first turn (+continuity); a non-virtual thread refuses loudly",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.pin",
		Description: "manual ordering: `thread pin` gives a top-level thread a fractional pin_order key so it renders ABOVE the auto-sorted block (--top/--bottom/--before/--after/--order); `thread unpin` clears it; pinning a child is refused; the key is cleared on archive AND reparent-under-another; routed to the owner",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.divider",
		Description: "dividers: `thread new --divider` records a visual node (agent_kind divider — no agent/pane/transcript, always pinned) rendered as a horizontal rule; agent verbs refuse loudly; it can't be archived or un-pinned (delete it); agent-shaped creation flags refused",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.session-name",
		Description: "configurable session naming: [[session_name]] cwd-regex rules in <SESH_HOME>/config.toml template the REAL tmux session name (named groups + {tid8}/{name}/{cwd}); applies to headed spawn AND revival minting; no match = default sesh_<name>; a broken config refuses the daemon loudly",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "thread.resume",
		Description: "revive an IDLE thread into a pane: recreate session + relaunch agent with --resume (conversation continuity; == headful under the unified model)",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.model",
		Description: "agent model selection: `thread new --model <m>` pins an opaque model on the thread (applied on spawn/resume/every headless turn), `send-headless --model` overrides it for one turn. Asserted on the OBSERVABLE model the agent actually ran (pi/claude: the model recorded in their transcript; codex: the exact model string reaching codex, proved by its loud rejection echoing it). LOCAL-only: the model is stored on the record + injected by the agent command builder, locality-independent; `--machine` routing of `thread new`/`send-headless` is proven by route.parity",
		Agents:      agentic,
		Localities:  []Locality{Local},
	})

	// ---- ticket layer ----
	Register(Feature{
		ID:          "ticket.create",
		Description: "create a ticket",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "ticket.list-by-thread",
		Description: "list the tickets assigned to a thread",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "ticket.send-prompt",
		Description: "deliver a ticket's prompt to its bound thread (touches agent send)",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "ticket.set-status",
		Description: "set ticket status, incl. agent-driven done",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "ticket.needs-input",
		Description: "derived view = active && thread waiting; incl. dead != needs-input",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "ticket.get",
		Description: "fetch one ticket (ticket get --id); --field prints a single field raw (prompt for clipboard/agents); the description field is gone",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "ticket.set",
		Description: "partial text-field update (ticket set --name/--prompt); only passed flags apply (status/thread go through set-status)",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "ticket.list-current",
		Description: "ticket list --current auto-detects the calling pane's thread ($SESH_THREAD_ID / @sesh-thread-id marker) and lists its tickets — for agents checking their assignment; resolved client-side before owner-routing (Local: a local-pane concept; routing covered by route.parity)",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "ticket.unbind",
		Description: "ticket unbind --id detaches a ticket from its thread (clears thread_id; an active ticket downgrades to ready, unattached); 'remove from thread'. Unknown id is loud",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "ticket.find",
		Description: "mesh-wide ticket lookup by id (`sesh ticket find --id`): the invoked daemon resolves its own store, else fans out to every peer (each answering local-only, over real ssh) and returns the first hit — the ticket record + its owning machine + bound-thread {id,name,parent}. The mechanism behind the Obsidian ticket note (an API client locating a ticket without knowing its machine). A ticket found nowhere is found=false (not an error); also surfaces closed_at_unix",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "ticket.list-all",
		Description: "mesh-wide ticket LISTING (`sesh ticket list --all-machines`): the invoked daemon merges its own tickets with every reachable peer's (each answering local-only, over real ssh), each entry stamped with its owning machine + bound-thread name — the data behind the Obsidian ticket browser. Unreachable peers are reported, not dropped",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "ticket.move",
		Description: "daemon-coordinated cross-machine ticket relocation (`sesh ticket move --from --to`): the INVOKED daemon pulls the record + every @blob() the prompt references from SRC and pushes them to DST, then deletes the source — so a ticket binds to a thread on any machine with its blobs carried along (co-located live join preserved). Real ssh hops; id-collision on the target is loud",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "blob.store",
		Description: "content-addressed file store (`blob add/ls/get/rm`): add→ls→get round-trips the bytes, identical bytes dedup to one hash, prefix resolution, rm removes, a missing/ambiguous ref is loud. Routes per --machine",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "blob.expand",
		Description: "prompt blob-token expansion (`blob expand`): @blob(<hex>) → the blob's absolute path on the serving daemon; @@blob() escapes to a literal; a token referencing no blob is a LOUD error (never a silent passthrough). Routes per --machine",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "fs.list",
		Description: "generic filesystem listing (`fs list --path`): the immediate SUBDIRECTORIES of an allow-listed home-rooted path on the serving daemon, ~-relative, dirs only; a path outside home (incl. ../ traversal) is a LOUD 403. Routes per --machine. Powers the Obsidian new-thread cwd pickers on mobile",
		Localities:  bothLoc,
	})

	Register(Feature{
		ID:          "host-cmd.run",
		Description: "host commands (`host-cmd list/run`): a manifest in <SESH_HOME>/host-commands/<provider>.toml declares named argv commands; run substitutes declared --arg values into argv (never a shell), refuses unknown/missing/dash-leading args loudly, runs async (start + long-poll) and reports exit code, stdout and stderr; a nonzero exit is a reported result, a timeout kills the process group. Routes per --machine",
		Localities:  bothLoc,
	})

	// ---- daemon / API ----
	Register(Feature{
		ID:          "daemon.lifecycle",
		Description: "daemon start/stop/status",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.spawn-mode",
		Description: "[spawn] launch policy: yolo/default/sandbox per agent (+args passthrough, --yolo/--sandbox overrides, --msg ready-send); observable on the real process argv; pi sandbox loud; LOCAL-only (the owner's config; routing exercises the same path)",
		Agents:      agentic,
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "thread.meta",
		Description: "arbitrary per-thread KV (meta set/get/unset/list); feeds [[tui.views]] meta.<key> predicates; missing keys loud",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.adopt",
		Description: "adopt a manually-launched agent (work-server panes only): true identity via argv/RPC socket/rollout; every ambiguity loud; LOCAL-only by design (pane ids are per-server)",
		Agents:      agentic,
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "thread.adopt-headless",
		Description: "adopt (no pane): register an EXISTING, not-running conversation (--session-id + --agent) as a durable headless thread; a send-headless turn RESUMES that real conversation (continuity); missing id/agent loud",
		Agents:      agentic,
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "thread.fork",
		Description: "new --fork-from [--message-id N]: branch a conversation's prefix under a fresh session id (headless-born, resumes from the branch point); the source is untouched",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.codex-session-capture",
		Description: "schema 46 (ticket 49d4299b): codex's late-minted session id is stamped onto the record by the notify reporter at each turn end — fork works on a LIVE headed codex thread, and killing+reviving two same-cwd codex threads lands each on its OWN conversation (no cwd+time discovery mis-landing); LOCAL-only by design (owner-side reporter + disk, like thread.adopt)",
		Agents:      []Agent{Codex},
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "thread.claude-trust",
		Description: "ticket 4b069b88: a headed claude spawn/revive pre-trusts its cwd in claude's global config (projects[cwd].hasTrustDialogAccepted), so a fresh git-repo box comes up at the input prompt instead of the workspace-trust dialog and a `thread send` issued right after readiness is answered; proven against an isolated CLAUDE_CONFIG_DIR that trusts nothing; remote = routed, the owner seeds",
		Agents:      []Agent{Claude},
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.revive-held-session",
		Description: "sesh#16: a claude conversation OWNED by a background session cannot be `--resume`d, so its thread is un-revivable (in production via ← ← on an empty prompt, which opens claude's agents view; see thread.claude-no-agent-view for the prevention). sesh does NOT pre-refuse (claude decides): `sesh doctor` reports every held thread, the failed revive names the holder and every remedy instead of the generic \"agent exited immediately\", and `--force` stops the holder (`claude stop`, conversation KEPT) for a REAL resume, reported in the output. Proven against claude's OWN registry put into the held state by `claude --bg --resume`, with a BASELINE resume asserted first and real-resume-vs-attach pinned on the pane's argv; remote = routed, the owner reads the registry and stops the session",
		Agents:      []Agent{Claude},
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.claude-no-agent-view",
		Description: "sesh#16: ← ← on an empty claude prompt opens claude's agent view, which moves the conversation into a claude BACKGROUND SESSION and strands the thread (the production cause, reproduced). sesh pins CLAUDE_CODE_DISABLE_AGENT_VIEW=1 into every claude pane it launches, spawn and revive alike; subagents and run_in_background shells are unaffected. Proven by delivering a real ← ← through tmux to a real claude against an isolated config dir and asserting on claude's OWN registry (no background session), the transcripts (no `continued-in`), the pane process's environ, and that the pane is still the thread's claude; remote = routed, the owner pins",
		Agents:      []Agent{Claude},
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.backup",
		Description: "backup/restore/copy: sha256-idempotent transcript backups into portable SQLite; restore --to-dir (all agents) / --native (claude; others reported Unsupported); copy composes them; remote = routed",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.backup-http",
		Description: "sesh#17: the transcript-file verbs (backup/restore/copy/import) are REMOTE-EXECUTION routed — `--machine` runs them ON the target over ssh even when the peer's transport is http, so --from/--to-dir/--native resolve on the target's filesystem and `copy --to <http peer>` completes; proved with an http peer whose ssh dest is deliberately broken: the routed restore must fail at the ssh hop carrying none of the local-execution fingerprints, while a client-only read over the same peer still succeeds over http",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "thread.subscribe",
		Description: "subscriptions: a subscribee's completed turns become submitted user turns in subscriber threads (owner-side engine on the eventer; dedup on the monotone reply count; cycle guard + --allow-cycle breaker); remote = cross-machine delivery via the routed send",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.transcript",
		Description: "the transcript-resolution layer (D0): owner-side locate+read of the agent's own conversation file + last-reply extraction with a monotone count; remote = routed (content never replicated)",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.delegate",
		Description: "sesh delegate: ephemeral one-shot headless worker — spawn, ask, await, print, ARCHIVE (retained-not-deleted; the contract holds on failure too); --keep leaves it active; --machine routes the whole verb",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.await",
		Description: "sesh await: block until a real turn completes (busy→idle) by polling the LOCAL mesh view — a peer's thread awaits with no forwarding; --timeout loud on expiry",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.notify",
		Description: "per-thread notification gate: [defaults] notifications at creation, thread notify --on/--off, hooks receive SESH_NOTIFY (policy stays in the hook)",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.send-respect-typing",
		Description: "the typing guard on every delivery into a live pane (thread send, ticket send-prompt, subscription delivery): a paste is appended to whatever a viewer has half-typed and submitted with it, so the owning daemon HOLDS a delivery while the session sees viewer input (tmux client_activity), pastes it once the pane has been quiet for [send] respect_typing (default 60s; --respect-typing overrides, 0 = now), and a delivery still held at the deadline FAILS loudly and auto-flags the thread with the undelivered message; --on-typing skip refuses instead of queueing, wait blocks the caller",
		Localities:  bothLoc,
	})
	// ---- scheduled work (_dev/SCHEDULING.md) ----
	Register(Feature{
		ID:          "schedule.crud",
		Description: "sesh schedule message/list/show/edit/pause/resume/remove over the real CLI (routed for remote): the record lives on the executing machine with its zone recorded, next_fire is recomputed on a clock edit and on resume, an unknown guard word / a spec that never fires / a duplicate name are loud at creation",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "schedule.message",
		Description: "a message schedule fires a real interval into a real agent thread: the text lands in the live pane and starts a turn; a stopped (headless) target gets a real headless turn under --when-headless turn, and is REVIVED into a pane first under --when-headless revive (conversation continuity through the daemon's own resume); every run is recorded",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "schedule.guards",
		Description: "the message guards against a REAL busy thread: --when-busy skip records 'skipped: busy' and delivers nothing, --if idle implies a dwell that holds off a just-idle target, a held thread is skipped (--ignore-hold overrides), an archived one is skipped (--allow-archived overrides), run-now --force bypasses them all",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "schedule.spawn",
		Description: "a spawn schedule creates a real thread per run (headless by default, --headed into a real pane) and delivers the prompt; the run row records the thread; auto-flag is disabled on run threads; --on-turn-end stop+archive really archives after the first turn ends, keep (the default) leaves the finished run readable; --if-previous skip suppresses a run while the previous one is still going",
		Agents:      agentic,
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "schedule.catchup",
		Description: "occurrences missed while the daemon was down: after a real stop/start across two due instants, catchup=skip rolls next_fire forward, counts the misses and replays nothing; catchup=once fires exactly one catch-up run",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "schedule.lifecycle",
		Description: "deleting the target thread removes its message schedules in the same transaction (the delete reports the count); max_fires leaves the record SPENT after the last delivered run; a one-shot --at is spent once it fires; the failure breaker ([schedules] disable_after_failures) leaves a schedule whose runs keep failing BROKEN, naming the reason; `schedule list` shows the live states (active, paused, broken) and names the spent/archived count it held back, --state/--all reveal them; `schedule archive`/`unarchive` move a record off and back onto the clock keeping its history; archiving the TARGET THREAD archives its active message schedules and un-archiving restores exactly those (the thread archive reports the count); `schedule prune` is the only delete sweep, refuses active and broken, and --dry-run removes nothing",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "thread.hold",
		Description: "park a thread until a future instant (thread hold --until/--until-unix), RELEASE it and its subtree from an ancestor's hold (--release), or clear both (--clear); the owning daemon derives `on_hold` against its clock from max(own, ancestors' own) — a live release, or being ARCHIVED, detaches the thread from that max and stops the walk there — so holds AND releases auto-expire; a --clear that leaves the thread parked by an ancestor fails loudly naming it; the TUI's default view hides on-hold threads, the `on hold` view shows them",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "thread.import",
		Description: "sesh import --from-v1: bring v1 records into v2 (uuid→id+session_id so resume works; per-machine; tags/parent/archived/created mapped; idempotent; --dry-run); transcripts untouched",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "daemon.doctor",
		Description: "sesh doctor: client checks (binary, config parse, SESH_MACHINE) + DAEMON-side checks (agents on the daemon's $SHELL PATH — the deploy-env failure class — tmux, peers); fail = non-zero exit",
		Localities:  []Locality{Local},
	})
	Register(Feature{
		ID:          "daemon.hooks",
		Description: "[[hooks]] event hooks: observed busy/head/lifecycle edges run user commands ($SHELL -c, event env); observer-bound across the mesh; list/enable/disable/test",
		Localities:  bothLoc,
	})
	Register(Feature{
		ID:          "daemon.mesh-read",
		Description: "cross-machine read via the peer mesh",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "ticket.ownership",
		Description: "single canonical owner; writes route to owner; read-cache elsewhere",
		Localities:  []Locality{Remote},
	})
	Register(Feature{
		ID:          "api.http-json",
		Description: "client-facing HTTP+JSON surface (CLI/TUI/Obsidian plugin)",
		Localities:  bothLoc,
	})
}
