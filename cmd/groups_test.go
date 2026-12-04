package cmd

import (
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// withBuiltinCommands runs initBuiltinCommands on root for 1 test. Cobra binds
// the completion scripts to the output writer of root when it creates them, so
// the test removes a completion command that it created. A later Execute then
// creates one for its own writer.
func withBuiltinCommands(t *testing.T, root *cobra.Command) {
	t.Helper()
	existed := slices.ContainsFunc(root.Commands(), isCompletion)
	initBuiltinCommands(root)
	if existed {
		return
	}
	t.Cleanup(func() {
		for _, c := range root.Commands() {
			if isCompletion(c) {
				root.RemoveCommand(c)
			}
		}
	})
}

// isCompletion reports whether c is cobra's completion command.
func isCompletion(c *cobra.Command) bool {
	return c.Name() == "completion"
}

// groupCommands returns every command below root that has subcommands,
// including the completion command that Execute registers.
func groupCommands(t *testing.T, root *cobra.Command) []*cobra.Command {
	withBuiltinCommands(t, root)

	var found []*cobra.Command
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if c.HasParent() && c.HasSubCommands() {
			found = append(found, c)
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	return found
}

// TestEveryGroupCommandRejectsAnUnknownName pins that each group command runs,
// so cobra checks its arguments, and that the check rejects a name that is not
// a subcommand.
func TestEveryGroupCommandRejectsAnUnknownName(t *testing.T) {
	for _, c := range groupCommands(t, rootCmd) {
		t.Run(contractPath(c), func(t *testing.T) {
			err := c.ValidateArgs([]string{"zzz"})

			if !c.Runnable() || err == nil {
				t.Errorf("runnable %v, error for zzz %v; want runnable with an error", c.Runnable(), err)
			}
		})
	}
}

// TestEveryGroupUsageShowsOnlyTheCommandLine pins that a runnable group keeps
// the usage line of a command without a run function: "<path> [command]",
// without "<path> [flags]".
func TestEveryGroupUsageShowsOnlyTheCommandLine(t *testing.T) {
	for _, c := range groupCommands(t, rootCmd) {
		t.Run(contractPath(c), func(t *testing.T) {
			want := "Usage:\n  " + c.CommandPath() + " [command]\n\n"

			got := c.UsageString()

			if !strings.HasPrefix(got, want) {
				t.Errorf("usage starts %q, want %q", got[:min(len(got), len(want)+40)], want)
			}
		})
	}
}
