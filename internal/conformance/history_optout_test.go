package conformance

import "os"

// Tests in this package start tmux servers whose panes run the user's
// interactive shell, with its full rc files, and type commands into them.
// MYRIG_NO_HISTORY=1 tells a myrig zshrc not to start shell-history recording
// (Atuin), so those commands never appear in the user's history. Every tmux
// server a test starts inherits it from this process's environment.
func init() { os.Setenv("MYRIG_NO_HISTORY", "1") }
