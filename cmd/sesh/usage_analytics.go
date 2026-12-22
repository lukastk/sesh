package main

import (
	"os"
	"strings"

	usageanalytics "github.com/lukastk/sesh/internal/usage"
)

var usagePlumbingCommands = map[string]bool{
	"context hook":          true,
	"cwd-label":             true,
	"daemon run":            true,
	"env hook":              true,
	"master window":         true,
	"thread headless-reply": true,
	"thread report-state":   true,
	"thread snapshot":       true,
	"tmux current":          true,
	"tmux master-current":   true,
}

// emitCLIUsage records only the stable command path, never free-form arguments,
// prompts, names, or file paths. Machine-internal plumbing is excluded so daemon
// supervision, status lines, and agent hooks cannot masquerade as human usage.
func emitCLIUsage(args []string) {
	if os.Getenv("SESH_USAGE_ROUTED") == "1" {
		return // the physical caller emitted before the ssh hop
	}
	name := usageCommandPath(args)
	if name == "" || usagePlumbingCommands[name] {
		return
	}
	ctx := map[string]any{"inTmux": os.Getenv("TMUX") != ""}
	if machine, _ := extractMachineFlag(args); machine != "" {
		ctx["targetMachine"] = machine
	}
	usageanalytics.Emit("sesh", "action", name, "shell", ctx)
}

func usageCommandPath(args []string) string {
	words := leadingWords(args)
	for n := len(words); n > 0; n-- {
		name := strings.Join(words[:n], " ")
		if _, ok := helpRegistry[name]; ok {
			return name
		}
	}
	return ""
}
