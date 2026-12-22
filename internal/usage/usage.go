// Package usage emits best-effort local usage events without delaying sesh actions.
package usage

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const emitter = "usage-emit"

// Emit starts usage-emit and immediately releases it. Capture must never delay or
// change the sesh action being measured; failures are appended to a visible state log.
func Emit(surface, kind, name, via string, ctx map[string]any) {
	if os.Getenv("MYRIG_NO_HISTORY") == "1" {
		return
	}
	path, err := exec.LookPath(emitter)
	if err != nil {
		logError(fmt.Errorf("%s is not on PATH: %w", emitter, err))
		return
	}
	args := []string{surface, kind, name, "--via", via, "--actor", actor()}
	if len(ctx) > 0 {
		payload, err := json.Marshal(ctx)
		if err != nil {
			logError(fmt.Errorf("encode context for %s: %w", name, err))
			return
		}
		args = append(args, "--ctx-json", string(payload))
	}

	log, err := openErrorLog()
	if err != nil {
		// The event can still be emitted; stderr is deliberately discarded rather
		// than painted over a running TUI's alternate screen.
		log = nil
	}
	cmd := exec.Command(path, args...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	// A quit action may tear down its tmux server immediately. A separate session
	// keeps the emitter alive long enough to finish its one append.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if log != nil {
		cmd.Stderr = log
	}
	if err := cmd.Start(); err != nil {
		if log != nil {
			_ = log.Close()
		}
		logError(fmt.Errorf("start %s for %s: %w", emitter, name, err))
		return
	}
	if log != nil {
		_ = log.Close() // the child retains its inherited descriptor
	}
	go func() {
		if err := cmd.Wait(); err != nil {
			logError(fmt.Errorf("%s for %s: %w", emitter, name, err))
		}
	}()
}

func actor() string {
	if value := strings.TrimSpace(os.Getenv("AI_AGENT")); value != "" {
		return "agent:" + value
	}
	if os.Getenv("PI_CODING_AGENT") != "" {
		return "agent:pi"
	}
	if os.Getenv("CLAUDECODE") != "" || os.Getenv("IN_CLAUDE_CODE") != "" {
		return "agent:claude-code"
	}
	return "human"
}

func errorLogPath() string {
	root := os.Getenv("XDG_STATE_HOME")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		root = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(root, "my-usage-analytics", "capture-errors.log")
}

func openErrorLog() (*os.File, error) {
	path := errorLogPath()
	if path == "" {
		return nil, fmt.Errorf("resolve usage error log: user home is unavailable")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
}

func logError(err error) {
	log, openErr := openErrorLog()
	if openErr != nil {
		return
	}
	defer log.Close()
	_, _ = fmt.Fprintf(log, "%s sesh usage: %v\n", time.Now().UTC().Format(time.RFC3339), err)
}
