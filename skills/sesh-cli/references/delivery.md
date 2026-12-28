# Messages, Pi commands, delegation, and state reporting

Bundled sesh-cli reference; load only for this task. See [the operational core](../SKILL.md)
for mandatory identity and safety rules. Dated incidents/version notes describe
the measured builds, not current fleet deployment.

<!-- BEGIN PRESERVED TOPIC -->
## Driving an agent, delegating, awaiting

```bash
sesh thread send --id <id> --text 'run the tests'          # live Pi: RPC steer; others: guarded terminal paste
sesh thread command --id <pi-id> --text '/compact retain the plan' --timeout 5m # explicit Pi command; real completion/error
sesh thread send --id <id> --text 'fix it' --wait --timeout 5m  # ...and block until the turn SETTLES (idle/blocked);
                                                           # fails fast (~5s) if the input produces no state change
sesh thread wait --id <id> --until settled --timeout 5m    # block until a state: busy|idle|blocked|settled
                                                           # (settled = idle-or-blocked; loud error naming the last state on timeout;
                                                           # non-zero if the thread's last headless turn failed)
sesh thread send-headless --id <id> --text 'summarize'     # run a stateless turn on an idle thread
sesh thread send-headless --id <id> --text 'quick check' --model anthropic/claude-haiku-4-5  # override the model for THIS turn only
sesh thread send --id <id> --text 'and also this'          # headless thread mid-turn: QUEUED, runs as its next turn
sesh thread queue --id <id>                                # list queued messages in delivery order (working=…)
sesh thread queue --id <id> --drop <seq>                   # drop one without delivering it
sesh thread queue --id <id> --resend <seq>                 # retry an UNDELIVERED pane message through the typing guard
sesh thread headless-reply --id <id> --json                # poll a headless turn's result
sesh await <id> --timeout 5m                               # block until a turn finishes (mesh-aware); non-zero if its headless turn failed
sesh delegate --agent pi 'summarize this repo'             # spawn worker → ask → reply → archive
sesh delegate --agent claude 'run CI' --cwd ~/proj --keep  # leave the worker active instead of archiving
sesh subscribe <subscribee> --from <subscriber>            # pipe one thread's turns into another
sesh thread send --id <id> --text 'now' --respect-typing 0 # bypass the typing guard for this one paste
```

**Sending to a headless thread (no pane) is a turn.** `thread send` on an idle headless
thread starts a turn at once, like `send-headless`. On a thread whose turn is in flight it
QUEUES the message (`--on-typing defer`, the default, or `wait`); when the turn ends the next
queued message runs as its own turn, in send order, one turn each. `--on-typing skip` refuses
instead. `send-headless` stays strict: it refuses while a turn is in flight and never queues.
A queued message is never dropped silently: a delivery that cannot start (the thread gained a
pane, its conversation cannot resume) flags the thread with the undelivered message and the
message stays queued, so `thread queue` shows it; fix the cause and the next turn end retries
it, or `thread queue --drop <seq>` removes it. The queue lives in the daemon's store, so it
survives a restart, but a restart does NOT run it: each thread with survivors is flagged
("survived a daemon restart") and the queue waits for the next send or turn end. `--wait` on
a headless send waits for that message's turn to settle; `delete` refuses while messages
are queued, and `archive` names them as an unmet condition (`--force` overrides).

**A failed headless turn is not a finished one.** `sesh await` and `thread wait` exit
non-zero with the reason, and `await --json` carries it as `turn_error`, although the
thread reads idle. `thread status --json` and `thread list --json` carry `turn_error`
too, and `thread info` shows it, so a caller polling `busy` should read it. It survives
a daemon restart and clears when the next turn starts or the thread starts in a pane.
It is capped, with the thread's env values removed; `thread headless-reply` has the full
text until the daemon restarts. `await` reads the merged mesh view, which lags a peer by
a sync round, so to send and then await a thread on another machine pass `--machine`.

**The typing guard (every paste into a live pane).** A pane paste is
`paste-buffer` then Enter, so text delivered while a human is mid-line in that
pane is appended to their half-typed prompt and SUBMITTED with it — the live
case was child threads reporting into a supervisor its user was typing in. So
for terminal-delivered agents (Claude/Codex/shell), the owning daemon holds every thread-level delivery (`thread send`, `ticket
send-prompt`, subscription deliveries, scheduled messages) while the thread's
session has seen viewer INPUT within `[send] respect_typing` (default 60s —
tmux's `client_activity`, bumped by keystrokes through an attached client, not
by agent output), and pastes it once the pane has been quiet that long. What a
held delivery does is `--on-typing`: **`defer`** (the default — the daemon queues
it per thread, FIFO, prints `deferred <id>` and delivers later; a delivery still
held at `[send] respect_typing_deadline` (10m) FAILS loudly and auto-flags the
thread with `undelivered message from …` as the reason, never pasting anyway; the
text is KEPT as an undelivered message, listed by `sesh thread queue --id <id>`, which
`--resend <seq>` delivers again through the guard and `--drop-undelivered <seq>` discards.
A held paste does not survive a daemon restart: it is failed with its text kept and the
thread is flagged),
**`wait`** (block the command until the pane is quiet, bounded by `--timeout`;
the default under `--wait`), or **`skip`** (refuse with a non-zero exit, queue
nothing — for periodic senders). `--respect-typing <dur>` overrides the window
per call (`0` = paste now regardless), `--typing-deadline <dur>` the bound. A
detached session (nobody viewing) is quiet by definition. NB tmux counts
ANY key as input — PgUp while reading holds the guard like typing does.

**The blocked guard (checked first, no bypass).** A terminal agent the hooks
report as **blocked** (claude's `AskUserQuestion` or a permission prompt) has a
dialog open, and a paste would land in the dialog, picking its highlighted
option, instead of reaching the conversation. So no paste goes into a blocked
thread: `defer` queues it (`deferred`, held reason `blocked`) and delivers it once
the thread unblocks or its turn ends and the typing window is quiet; time spent
blocked does not count towards the typing deadline. `wait` and `skip` refuse at
once with a non-zero exit. `--respect-typing 0` turns off only the typing guard.
Answer the dialog in the terminal. Pi and mypi take RPC steering and are exempt.

**Browser send (`POST /v1/browser/threads/action`, capability `browser.send-v1`).**
Two additional actions, both owner-routed through the same `[browser_hub]` policy as
every other verb and both carrying a caller-minted `request_id` UUID:

- `send` delivers into a LIVE pane through the per-kind path above — literal RPC
  steering for pi and mypi, the guarded terminal paste for claude and codex. The
  typing guard's window for these sends is `[send] browser_respect_typing` (default:
  `respect_typing`): a browser send is the UI user's own message, so a machine can set it
  to `"0s"` and the user never waits on their own typing, while agent, subscription and
  scheduled deliveries keep `respect_typing`. The browser ticket send
  (`POST /v1/browser/tickets/send-prompt`) is the same kind of message: it uses this
  window and defaults to `on_typing=skip`, so it is sent or refused at once and never held.
  The blocked-dialog guard still applies. `on_typing` accepts only `defer`
  (the default, which queues exactly like a CLI deferred send) or `skip`. There is
  no `wait` (it would hold a browser, and a hub→peer, request open for the whole
  guard budget) and no force.
- `send_headless` starts one headless turn on an IDLE thread; a live pane or an
  in-flight turn is refused.

Outcomes are explicit and never implicit: `sent`, `deferred` (with `held_reason`
`typing` or `blocked`), `skipped_typing`, `refused_blocked` (`skip` into a thread
blocked on a dialog), `refused_busy`, `refused_dead`, `uncertain`. **`sent` is submission, not
completion** — observe the turn through live-v1, the display projection, or
`headless-reply`. `uncertain` is only the PI_DELIVERY case: an RPC message whose
ACK did not arrive, where submission may or may not have happened; do not retry it
blindly. The owner records each `request_id` with its outcome in a bounded
in-memory window, so a browser retry after a dropped connection REPLAYS the
recorded outcome (`replayed: true`) instead of delivering a second copy; a
concurrent duplicate waits for the first attempt rather than racing it. Reusing one
`request_id` for a different thread, action or message text is a loud conflict, and
a request refused before delivery does not burn its id. The window is in-memory and
bounded: after eviction or a daemon restart a replay is a NEW delivery, and the
response says `replayed: false`. Text is delivered verbatim — the browser send does
not expand `@blob()`, because browser attachments belong to the bounded transfer
subsystem below.

**Browser display projection (`GET /v1/browser/threads/display`, capability
`browser.display-v1`).** `?id=<uuid>&cursor=<opaque>&limit=<1-500>` returns Sesh's
own basic chat view (`"source":"sesh-display-v1"`) of one resolved native
conversation file, for claude, codex, pi and mypi, whether the thread is live,
headless-idle or stopped. It reads the owner's disk only: no subprocess, no socket,
no pane, and it never starts or signals an agent to serve a read. Items are one per
native record, in file order, with a stable `id` (the harness's own record id, else
`L<seq>`), a `role` (`user`/`assistant`/`system`/`tool`), the record's own
`native_type`/`native_subtype`, `at_unix_ms` where the native record has a
timestamp, bounded `text` and flagged bounded `thinking`, and `tools` summaries
(name + bounded input, output + `is_error`); every bound sets an explicit
`*_truncated` flag. `injected` marks a user-role record the HARNESS wrote (codex
`<environment_context>`, claude `isMeta`); nothing is dropped for it. Records with
no conversation content are counted in `coverage.skipped_records`, not rendered.
`coverage` names the source file, format, line window, `total_lines`, `complete`
(this page holds every projected item in the FILE — never a claim about an agent's
complete logical branch history) and `byte_limited`. `turn_status` is derived from
the file TAIL through each harness's own turn-status reader, so paging back still
reports the conversation's current state. `newer_cursor` is always present and is
the forward-poll token; `older_cursor` appears only when older items exist. Cursors
are opaque and bound to the thread's current resolved source file, so a rotated
native session (a claude compaction) refuses a stale cursor instead of paging a
different file's line numbers. For pi/mypi this is deliberately the BASIC view:
`pi.session-history` remains the authority for rich current-branch history.

**Browser attachment delivery.** File bytes use bounded owner-routed HTTP chunks, never
Pi RPC/WebSocket frames. Immediately before an explicit dispatch, Sesh prepares opaque
15-minute leases for one immutable request and exact stream/session/epoch. The Pi socket
may resolve them only under the all-present transfer triple
`SESH_PI_TRANSFER_THREAD_ID`/`SESH_PI_TRANSFER_INBOX`/`SESH_PI_TRANSFER_API_SOCKET`,
which Sesh replaces from one authoritative thread UUID rather than deriving from inherited
`SESH_THREAD_ID` or a basename. An absent or stale consumer marker means unsupported
transfer. Upload/lease retries do not authorize replaying a possibly admitted agent
mutation—reconcile that request against its original target.

**Stopped native artifact reads.** Metadata paging uses Pi's separate artifact protocol,
not transcript/history parsing. Explicit stopped inline bytes are complete-object reads:
Sesh buffers bounded subprocess/peer output, validates child success, byte count and SHA-256,
then rechecks the canonical stopped session before responding. Nonzero child exit discards
any partial stdout. Direct reads do not create retained artifacts; durable copies still enter
through the typed Unix-local managed-artifact publication seam.

**Durable native-output mapping.** Native output references are reconciled by the exact
`(thread UUID, native session UUID, publication UUID)` key, not by parsing transcript text or
inventing an input-reference CLI. The producer's current transfer target resolves the key through
the Unix socket before bytes are copied into the existing managed-artifact store. Sesh persists
the pending mapping first, repairs either expected half of an interrupted resolve, accepts a
newer transfer target only when it names the same native session, and never retargets the
artifact's immutable original stream/session/epoch. Browser clients batch-query publication IDs
through the authenticated owner route. `unavailable` and `expired` are durable terminal answers;
artifact cleanup does not turn them back into `unmapped`.

**State authority.** A headful thread's busy/idle normally comes from a pane
content-diff heuristic, but pi and claude threads carry an in-agent reporter
(a pi extension / claude hooks, installed via myagent/myrig) that reports turn
starts/ends EXACTLY — the snapshot's `state_authority` field says which
mechanism decided (`reported` or `heuristic`; absent for headless threads).
Reporters use `sesh thread report-state` — a mechanism verb you normally never
type: stale `--seq` values are refused, and authority is dropped automatically
when the thread's pane dies. The reporter also passes the agent's live
`--agent-session` id on every lifecycle report, which the daemon stamps onto the
thread record (schema 46). Pi captures it from the current callback's session
manager, dedupes `(event, session)` rather than event alone, and awaits the
session-start binding: `/new`, `/resume`, `/fork`, and reload can rotate the
session-owned live socket even when busy/idle stays unchanged. Thus `resume`/reopen
lands on the session the agent is ACTUALLY in instead of relying on the
fragile leaf resolver. (**Background agents** — claude's `agents` feature — run
OUTSIDE the sesh pane, under claude's machine-global daemon, so sesh can't
resume a conversation while one holds it: `resume` surfaces claude's own
"currently running as a background agent" refusal, and you either attach via
`claude agents` or branch a copy. Worse, a bg process INHERITS `SESH_THREAD_ID`
from whatever started that daemon, so it reports under an unrelated thread's id;
the hook now reports nothing from a bg session, and the daemon independently
refuses any `--agent-session` whose transcript lives under a different working
directory than the thread's — a refusal logged loudly, keeping the stored id.
Before both guards a bg agent could write its conversation onto a stranger's
record, stranding the real thread on a stale transcript.) Two SYMMETRIC staleness bounds drop a report the
pane contradicts (loudly, in the daemon log, degrading to `heuristic` so it is
visible): a reported-BUSY on a pane byte-stable for 2 minutes (the lost-turn_end
class — claude's Stop hook does not fire on a user interrupt/Esc, which would
otherwise pin busy until the next prompt), and a reported-IDLE on a pane that
has been ANIMATING for 2 minutes (the reporter isn't tracking turns — a session
that predates the reporter hooks, or hooks that stopped firing — which would
otherwise mask a running turn as idle). Blocked (question/approval) reports are
exempt from the busy bound — those panes are legitimately static — and so is
background work (below).

**Background work counts as busy** (schema 65). An agent that ends its turn with
background work still running is not finished. claude's Stop hook carries its
in-flight background tasks (background shells, Monitors, background subagents, MCP
tasks, workflows) and its in-session wake-ups (`ScheduleWakeup`, `CronCreate`,
`/loop`), and the reporter forwards them with `turn_ended` as `--background-json`.
While any TASK is in flight the thread reads **busy**, and the snapshot, row and
`thread status` carry the work as `background` (`thread status` prints
`background: 1 shell: npm run dev`; the TUI's `bg` column shows `1 shell`). claude
wakes itself when a task finishes, and that turn's Stop reports the new set; an
empty set returns the thread to idle. Wake-ups alone do not make a thread busy —
each wake-up runs a real turn — but they are shown (`wake` / `+w`). Consequences:
a thread with a never-ending background job (a dev server) stays busy for as long
as it runs, so `thread wait --until idle`, schedules that skip busy threads, and
`env set` (without `--force`) all wait on it. `background` absent means **not
reported** — a heuristic thread, an agent without this reporter (codex, pi), a
claude too old to send it, or a daemon restarted since the last turn end — never
"nothing running"; `thread status` prints `not reported` vs `none`. A task killed
while claude sits idle only clears at claude's next turn end. codex threads stay heuristic for busy (no
turn-start surface), but their `notify` hook — wired into the codex config by
sesh at spawn — still reports turn ENDS for flagging, and since schema 46 that
report also carries codex's OWN session id, which the daemon stamps onto the
thread record (codex mints its id on its first turn — without this a headed
codex thread could not be forked while live, and reviving it fell back to a
cwd+time rollout guess that could land on a same-cwd sibling's conversation).

**Flags (`sesh thread flag`).** The flag is the "look at this thread" marker:
the daemon auto-flags when a turn ends or the agent stalls on a question /
approval prompt (claude's AskUserQuestion flags with the question as the
reason) — attended or not (no attended gate since 2026-07-25); nothing ever
auto-clears a flag.
`thread flag --off` clears; `--disable` suppresses auto-flagging for a thread
(parent-monitored children; also clears any current flag); `--enable`
re-allows it; `--on` flags manually AND re-enables a disabled thread (one
rule). Heuristic busy→idle edges flag only for agents opted in via `[flags]
heuristic_agents = ["codex"]` in config.toml (default: none — reporter edges
are exact, the heuristic can mistake your own typing-settle for a turn end).

### Headed Pi messages and explicit commands (API 53)

Everything in this section applies to `mypi` exactly as to `pi`: the patched fork
speaks the same RPC protocol on the same `pi-rpc-sockets` paths, so `thread send`,
`thread command`, drafts, request-UUID recovery and the no-paste-fallback rule are
identical. Only the executable a LAUNCH runs differs (see the config reference).

Pi `thread send` is literal RPC input: even `/compact` is a MESSAGE, not a command.
It preserves the editor draft, bypasses terminal typing guards, and steers after a
running tool completes. This applies to initial `--msg`, tickets, subscriptions and
schedules too. Missing/broken sockets fail loudly; there is **no paste fallback** and
no automatic retry after an uncertain delivery. `sent` acknowledges submission, not
model completion (`--wait` observes the turn as before).

Use `thread command --text '/compact [instructions]' --timeout 5m` for compaction;
it returns success only after Pi's completion callback, and reports errors such as
`Nothing to compact`. Also supported: `/model <pattern>`, `/thinking [level]`,
`/name [name]`, `/session` (structured session/context/model info), and registered
extension commands, templates and `/skill:<name>`. Resource dispatch reports
**submitted**, not completed: Pi's public API cannot report asynchronous resource
handler failures to RPC callers; inspect Pi's UI/transcript for those. No UI pickers,
auth, reload, or session-replacement commands (`/new`, `/resume`, `/fork`, etc.).

The command prints a request UUID before sending. After timeout/lost response,
`thread command --id <id> --request-id <uuid> --timeout 5m [--json]` polls without
re-executing. A timeout does not cancel; never blindly resend. Results expire an
hour after completion and are lost on Pi reload/exit. Commands require
pi-rpc-socket 0.2.0/protocol 2: if needed and authorized, update the extension and
manually run `/reload` in Pi — never reload automatically. Existing
0.1.0 runtimes already support ordinary message delivery; no reload is needed for
that. Transcript lookup also honours Pi's `PI_CODING_AGENT_DIR` override.
