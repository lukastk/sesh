// Command sesh is the single sesh v2 binary. It is mechanism, not UX: explicit
// flags or explicit config policy, no hidden magic defaults, machine-readable
// output. Ergonomics live in myrig wrappers, never here.
//
// Phase 0 ships only the `matrix` subcommand, which reports the feature-matrix
// state. Subsequent phases add daemon/tmux/thread/ticket subcommands.
package main

import (
	"fmt"
	"os"

	"github.com/lukastk/sesh/internal/config"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	// Help is intercepted BEFORE routing/dispatch so `sesh <cmd> [sub] --help`,
	// `sesh -h`, and `sesh help <cmd> [sub]` all print the registry's help (stdout,
	// exit 0) regardless of any other flags (e.g. a stray --machine).
	if path, ok := resolveHelpRequest(os.Args[1:]); ok {
		printCommandHelp(path)
		return
	}

	// `--allow-unverified` is a pseudo-global too (see extractAllowUnverifiedFlag):
	// strip it and record it before anything reads the subcommand, so it works
	// whether it precedes or follows the verb.
	if allow, rest := extractAllowUnverifiedFlag(os.Args[1:]); allow {
		allowUnverifiedCurrent = true
		os.Args = append([]string{os.Args[0]}, rest...)
		if len(os.Args) < 2 {
			usage()
			os.Exit(2)
		}
	}

	emitCLIUsage(os.Args[1:])

	// `--machine X` is a pseudo-global routing flag handled before dispatch: if X is
	// a remote peer, forward the command there over the peer's EXPLICIT transport —
	// ssh (a real ssh hop) or http (the peer's TCP API, reached through the LOCAL
	// daemon's /v1/route proxy since schema 51). Local-only meta commands (`peer`,
	// `matrix`, help) are excluded — their own args may legitimately contain
	// `--machine` (e.g. `peer add --machine Q`). After a routed mutation the local
	// daemon's cached view of the peer is re-synced at once: by nudgeLocalMesh on the
	// ssh path, by the route proxy itself on the http path.
	if routableSubcommand(os.Args[1]) {
		machine, rest := extractMachineFlag(os.Args[1:])
		// No --machine: a `thread` verb whose --id names a thread another machine owns
		// runs there (see findthread.go). A local match, or no match, stays local.
		if machine == "" {
			inferred, err := remoteMachineForThreadID(config.Load(), rest)
			if err != nil {
				fmt.Fprintln(os.Stderr, "sesh:", err)
				os.Exit(1)
			}
			machine = inferred
		}
		if machine != "" {
			cfg := config.Load() // the LOCAL config — captured before routing can set SESH_ROUTE_MACHINE
			if machine != cfg.Machine {
				// handled=true: ran remotely over ssh (done). handled=false: pointed
				// this process at the peer through the local daemon (SESH_ROUTE_MACHINE
				// now set) — continue local dispatch, where daemonClient reaches it.
				handled, err := routeMachine(cfg, machine, rest)
				if err != nil {
					fmt.Fprintln(os.Stderr, "sesh:", err)
					os.Exit(1)
				}
				if handled {
					nudgeLocalMesh(cfg, machine)
					return
				}
				// http-routed (schema 51): the command goes THROUGH the local daemon's
				// /v1/route proxy, which re-syncs the peer's cached view itself after a
				// successful mutation — no separate nudge from here.
			}
			// machine == self, or http-routed: drop the flag and run locally.
			os.Args = append([]string{os.Args[0]}, rest...)
		}
	}

	switch os.Args[1] {
	case "help-tree":
		fmt.Print(renderHelpTree())
	case "matrix":
		if err := runMatrix(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh matrix:", err)
			os.Exit(1)
		}
	case "daemon":
		if err := runDaemon(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh daemon:", err)
			os.Exit(1)
		}
	case "tmux":
		if err := runTmux(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh tmux:", err)
			os.Exit(1)
		}
	case "shell":
		if err := runShell(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh shell:", err)
			os.Exit(1)
		}
	case "thread":
		if err := runThread(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh thread:", err)
			os.Exit(1)
		}
	case "resume": // top-level alias for `sesh thread resume`
		if err := runThread(append([]string{"resume"}, os.Args[2:]...)); err != nil {
			fmt.Fprintln(os.Stderr, "sesh resume:", err)
			os.Exit(1)
		}
	case "ticket":
		if err := runTicket(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh ticket:", err)
			os.Exit(1)
		}
	case "schedule":
		if err := runSchedule(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh schedule:", err)
			os.Exit(1)
		}
	case "blob":
		if err := runBlob(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh blob:", err)
			os.Exit(1)
		}
	case "fs":
		if err := runFs(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh fs:", err)
			os.Exit(1)
		}
	case "host-cmd":
		if err := runHostCmd(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh host-cmd:", err)
			os.Exit(1)
		}
	case "tui":
		if err := runTUI(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh tui:", err)
			os.Exit(1)
		}
	case "info":
		if err := runInfo(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh info:", err)
			os.Exit(1)
		}
	case "whoami":
		if err := runWhoami(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh whoami:", err)
			os.Exit(1)
		}
	case "delegate":
		if err := runDelegate(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh delegate:", err)
			os.Exit(1)
		}
	case "model":
		if err := runModel(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh model:", err)
			os.Exit(1)
		}
	case "context":
		if err := runContext(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh context:", err)
			os.Exit(1)
		}
	case "env":
		if err := runEnv(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh env:", err)
			os.Exit(1)
		}
	case "idle-stop":
		if err := runIdleStop(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh idle-stop:", err)
			os.Exit(1)
		}
	case "meta":
		if err := runMeta(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh meta:", err)
			os.Exit(1)
		}
	case "backup":
		if err := runBackup(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh backup:", err)
			os.Exit(1)
		}
	case "restore":
		if err := runRestore(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh restore:", err)
			os.Exit(1)
		}
	case "copy":
		if err := runCopy(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh copy:", err)
			os.Exit(1)
		}
	case "tail":
		if err := runTail(config.Load(), os.Args[2:], false); err != nil {
			fmt.Fprintln(os.Stderr, "sesh tail:", err)
			os.Exit(1)
		}
	case "transcript":
		if err := runTail(config.Load(), os.Args[2:], true); err != nil {
			fmt.Fprintln(os.Stderr, "sesh transcript:", err)
			os.Exit(1)
		}
	case "subscribe":
		if err := runSubscribe(config.Load(), os.Args[2:], false); err != nil {
			fmt.Fprintln(os.Stderr, "sesh subscribe:", err)
			os.Exit(1)
		}
	case "unsubscribe":
		if err := runSubscribe(config.Load(), os.Args[2:], true); err != nil {
			fmt.Fprintln(os.Stderr, "sesh unsubscribe:", err)
			os.Exit(1)
		}
	case "subscriptions":
		if err := runSubscriptions(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh subscriptions:", err)
			os.Exit(1)
		}
	case "await":
		if err := runAwait(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh await:", err)
			os.Exit(1)
		}
	case "hooks":
		if err := runHooks(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh hooks:", err)
			os.Exit(1)
		}
	case "import":
		if err := runImport(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh import:", err)
			os.Exit(1)
		}
	case "doctor":
		if err := runDoctor(config.Load(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh doctor:", err)
			os.Exit(1)
		}
	case "cwd-label":
		if err := runCwdLabel(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh cwd-label:", err)
			os.Exit(1)
		}
	case "mesh":
		if err := runMesh(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh mesh:", err)
			os.Exit(1)
		}
	case "master":
		if err := runMaster(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh master:", err)
			os.Exit(1)
		}
	case "peer":
		if err := runPeer(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "sesh peer:", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "sesh: unknown command %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

// usage is the BRIEF error-path message (stderr). Rich help (stdout, exit 0) is the
// help registry, reached via `sesh help` / `sesh <cmd> --help` (see help.go).
func usage() {
	fmt.Fprintln(os.Stderr, "sesh — multi-machine coding-agent session management")
	fmt.Fprintln(os.Stderr, "\nusage: sesh <command> [args]")
	fmt.Fprintln(os.Stderr, "run `sesh help` for the command list, or `sesh <command> --help` for one command.")
}
