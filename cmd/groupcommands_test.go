package cmd

import (
	"slices"
	"testing"

	"github.com/spf13/cobra"
)

// groupCommandPaths lists every group command by its path below root. The
// end-to-end cases in e2e/group_commands_test.go list the same paths.
var groupCommandPaths = []string{
	"addresses",
	"addresses metrics",
	"cities",
	"cities metrics",
	"completion",
	"config",
	"contractors",
	"counties",
	"counties metrics",
	"decisions",
	"jurisdictions",
	"jurisdictions metrics",
	"permits",
	"properties",
	"states",
	"tags",
	"zipcodes",
}

// TestGroupCommandsListEveryGroupCommand keeps groupCommandPaths equal to the
// group commands of the command tree.
func TestGroupCommandsListEveryGroupCommand(t *testing.T) {
	rootCmd.InitDefaultHelpCmd()
	rootCmd.InitDefaultCompletionCmd()
	var found []string
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if c.HasParent() && c.HasSubCommands() {
			found = append(found, contractPath(c))
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}

	walk(rootCmd)

	slices.Sort(found)
	if !slices.Equal(found, groupCommandPaths) {
		t.Errorf("group commands in the tree %v, listed %v", found, groupCommandPaths)
	}
}
