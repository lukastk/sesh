package tui

import (
	"strings"
	"testing"

	"github.com/lukastk/sesh/internal/api"
)

// machineStatusModel is a grid with one reachable peer, so the per-machine sync line
// is the only thing that can contribute "synced" to the rendered footer.
func machineStatusModel(show bool) Model {
	return Model{
		machine:           "mymain",
		width:             120,
		height:            40,
		fetchedAt:         100,
		showMachineStatus: show,
		machines: []api.MachineView{
			{Machine: "mymain", Self: true, Reachable: true},
			{Machine: "ideapad", Reachable: true, SyncedAtUnix: 99},
		},
	}
}

// The per-machine status lines are hidden by default: the footer shows no "synced" line
// and the row budget does not reserve a line for the peer.
func TestMachineStatusHiddenByDefault(t *testing.T) {
	m := machineStatusModel(false)
	if v := m.View(); strings.Contains(v, "synced") {
		t.Errorf("default footer should not show the per-machine sync line:\n%s", v)
	}
	shown := machineStatusModel(true)
	if v := shown.View(); !strings.Contains(v, "ideapad · synced 1s ago") {
		t.Errorf("with showMachineStatus the peer's sync line should render:\n%s", v)
	}
	// The row budget must track what View draws: showing the status adds exactly one
	// chrome line per peer, so the budget shrinks by one when the lines come back.
	if got, want := shown.chromeLines()-m.chromeLines(), 1; got != want {
		t.Errorf("chromeLines delta with one peer = %d, want %d", got, want)
	}
}

// toggle-machine-status flips the flag, leaves the row set alone (no refetch, cursor
// unchanged), and is the only path that brings the lines back.
func TestMachineStatusToggleCommand(t *testing.T) {
	m := machineStatusModel(false)
	m.cursor = 3
	mm, cmd := m.runCommand("toggle-machine-status")
	got := mm.(Model)
	if !got.showMachineStatus {
		t.Errorf("toggle-machine-status should flip showMachineStatus false->true")
	}
	if cmd != nil {
		t.Errorf("toggle-machine-status must not refetch; got a command")
	}
	if got.cursor != 3 {
		t.Errorf("toggle-machine-status must not move the cursor; got %d", got.cursor)
	}
	back, _ := got.runCommand("toggle-machine-status")
	if back.(Model).showMachineStatus {
		t.Errorf("second toggle-machine-status should hide the lines again")
	}
}
