package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// Cobra rejects an unknown command name only on root. Below root, a command
// without a run function prints its help and exits 0 for any argument, so a
// mistyped subcommand reads as a success. Every group command therefore has
// groupArgs and printGroupHelp, and the root's pre-run work skips it.

// runnableUsageLine is the start of cobra's usage template, which prints the
// use line of every runnable command.
const runnableUsageLine = "Usage:{{if .Runnable}}"

func init() {
	// A group command is runnable only to print its help. Its usage keeps the
	// single "<path> [command]" line of a command without a run function.
	rootCmd.SetUsageTemplate(strings.Replace(rootCmd.UsageTemplate(),
		runnableUsageLine, "Usage:{{if and .Runnable (not .HasSubCommands)}}", 1))
}

// checksNames reports whether the Args check of cmd is one of the name checks
// below: a group command or cobra's help command.
func checksNames(cmd *cobra.Command) bool {
	return cmd.HasParent() && (cmd.HasSubCommands() || cmd.Name() == "help")
}

// printGroupHelp is the run function of every group command.
func printGroupHelp(cmd *cobra.Command, _ []string) error {
	return cmd.Help()
}

// groupArgs is the Args check of every group command.
func groupArgs(cmd *cobra.Command, args []string) error {
	return checkNames(cmd, commandNames(cmd, args))
}

// helpTopicArgs is the Args check of cobra's help command, which prints
// "Unknown help topic" and exits 0 for a topic that names no command.
func helpTopicArgs(cmd *cobra.Command, args []string) error {
	return checkNames(cmd.Root(), commandNames(cmd, args))
}

// commandNames returns the arguments that cobra reads as command names: those
// before "--", without an empty string or a lone "-".
func commandNames(cmd *cobra.Command, args []string) []string {
	if dash := cmd.ArgsLenAtDash(); dash >= 0 {
		args = args[:dash]
	}
	var names []string
	for _, arg := range args {
		if arg != "" && arg != "-" {
			names = append(names, arg)
		}
	}
	return names
}

// checkNames follows names from parent down the command tree and returns the
// unknown-command error for the first name that is no command. On root it is
// cobra's own error. Below root it is the error of the group, with its valid
// subcommands. In "<group> help <path>" the check follows path from the group.
func checkNames(parent *cobra.Command, names []string) error {
	if parent.HasParent() && len(names) > 0 && names[0] == "help" {
		names = names[1:]
	}
	target, rest, err := parent.Find(names)
	if err != nil {
		return err
	}
	if len(rest) == 0 || !target.HasSubCommands() {
		return nil
	}
	if target != parent {
		return checkNames(target, rest)
	}

	var valid []string
	for _, sub := range parent.Commands() {
		if sub.IsAvailableCommand() {
			valid = append(valid, sub.Name())
		}
	}
	return fmt.Errorf("unknown command %q for %q; valid subcommands: %s",
		rest[0], parent.CommandPath(), strings.Join(valid, ", "))
}

// initBuiltinCommands creates cobra's help and completion commands and gives
// them the checks above. Cobra creates both only when it executes, and it
// keeps a command that already exists.
func initBuiltinCommands(root *cobra.Command) {
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	for _, sub := range root.Commands() {
		switch sub.Name() {
		case "help":
			sub.Args = helpTopicArgs
		case "completion":
			sub.Args = groupArgs
			sub.RunE = printGroupHelp
		}
	}
}
