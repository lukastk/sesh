package main

import "testing"

func TestUsageCommandPathKeepsOnlyRegistryPath(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"thread", "rename", "--id", "secret-id", "--name", "secret name"}, "thread rename"},
		{[]string{"blob", "add", "/private/path"}, "blob add"},
		{[]string{"resume", "--id", "abc"}, "resume"},
		{[]string{"not-a-command"}, ""},
	} {
		if got := usageCommandPath(tc.args); got != tc.want {
			t.Errorf("usageCommandPath(%q) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestUsagePlumbingCommandsAreKnownRegistryPaths(t *testing.T) {
	for name := range usagePlumbingCommands {
		if _, ok := helpRegistry[name]; !ok {
			t.Errorf("plumbing exclusion %q is not a help-registry command", name)
		}
	}
}
