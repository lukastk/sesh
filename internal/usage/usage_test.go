package usage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEmitStartsEmitterWithSchemaArguments(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "args")
	emitterPath := filepath.Join(dir, emitter)
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$USAGE_TEST_OUT\"\n"
	if err := os.WriteFile(emitterPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("USAGE_TEST_OUT", out)
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("AI_AGENT", "pi")
	t.Setenv("MYRIG_NO_HISTORY", "")

	Emit("sesh", "action", "thread rename", "shell", map[string]any{"targetMachine": "macbook"})

	var data []byte
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var err error
		data, err = os.ReadFile(out)
		if err == nil && len(data) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	got := string(data)
	for _, want := range []string{"sesh\n", "action\n", "thread rename\n", "--via\n", "shell\n", "--actor\n", "agent:pi\n", `{"targetMachine":"macbook"}`} {
		if !strings.Contains(got, want) {
			t.Fatalf("emitter argv missing %q:\n%s", want, got)
		}
	}
}

func TestEmitOptOutStartsNothing(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "called")
	emitterPath := filepath.Join(dir, emitter)
	if err := os.WriteFile(emitterPath, []byte("#!/bin/sh\ntouch \"$USAGE_TEST_OUT\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("USAGE_TEST_OUT", out)
	t.Setenv("MYRIG_NO_HISTORY", "1")
	Emit("sesh", "action", "quit", "hotkey", nil)
	time.Sleep(50 * time.Millisecond)
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("opted-out emitter ran: %v", err)
	}
}

func TestMissingEmitterIsLogged(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("MYRIG_NO_HISTORY", "")
	Emit("sesh", "action", "quit", "hotkey", nil)
	data, err := os.ReadFile(filepath.Join(dir, "my-usage-analytics", "capture-errors.log"))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); !strings.Contains(got, "usage-emit is not on PATH") {
		t.Fatalf("missing-emitter error not logged: %s", got)
	}
}
