package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// withBuiltinCommands runs initBuiltinCommands on root for 1 test and undoes
// it after the test. Cobra's help and completion commands get back the Args and
// RunE they had before the checks, and a built-in command that was not on root
// before the test leaves it. Cobra binds the completion scripts to the output
// writer of root when it creates them, so a later Execute creates its own.
func withBuiltinCommands(t *testing.T, root *cobra.Command) {
	t.Helper()
	present := map[*cobra.Command]bool{}
	for _, c := range root.Commands() {
		present[c] = true
	}
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	type checks struct {
		args cobra.PositionalArgs
		runE func(*cobra.Command, []string) error
	}
	saved := map[*cobra.Command]checks{}
	for _, c := range root.Commands() {
		if isBuiltin(c) {
			saved[c] = checks{c.Args, c.RunE}
		}
	}
	initBuiltinCommands(root)
	t.Cleanup(func() {
		for c, s := range saved {
			c.Args, c.RunE = s.args, s.runE
			if !present[c] {
				root.RemoveCommand(c)
			}
		}
	})
}

// isBuiltin reports whether c is cobra's help or completion command.
func isBuiltin(c *cobra.Command) bool {
	return c.Name() == "help" || c.Name() == "completion"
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
