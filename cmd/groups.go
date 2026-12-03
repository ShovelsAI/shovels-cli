package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Cobra rejects an unknown command name only on root. A group command below
// root without a run function prints its help and exits 0 for any argument, so
// a mistyped subcommand looks like a success. Every group command therefore
// has groupArgs and runGroup, and cobra parses all arguments itself. The checks
// here read only the positional arguments that cobra parsed.

// groupArgs is the Args check of every group command. Cobra runs it after it
// parses the flags and before the root's pre-run hooks. An unknown name gets
// the unknown-command error. Anything else returns pflag.ErrHelp, so cobra
// prints the group's help and exits 0 without running any pre-run hook, as for
// a group without a run function.
func groupArgs(cmd *cobra.Command, args []string) error {
	if err := unknownSubcommand(cmd, beforeDash(cmd, args)); err != nil {
		return err
	}
	return pflag.ErrHelp
}

// runGroup makes a group command runnable, so that cobra calls groupArgs.
// groupArgs returns an error on every call, so cobra never calls runGroup.
func runGroup(*cobra.Command, []string) error {
	return pflag.ErrHelp
}

// unknownSubcommand returns the unknown-command error when the first name in
// args names no subcommand of group, and nil otherwise. In "<group> help
// <name>" it checks name. A flag in args ends the names, because only a name
// before it is known to be one.
func unknownSubcommand(group *cobra.Command, args []string) error {
	names := leadingNames(args)
	if len(names) > 0 && names[0] == "help" {
		names = names[1:]
	}
	if len(names) == 0 {
		return nil
	}
	if found, _, _ := group.Find(names[:1]); found != group {
		return nil
	}

	var valid []string
	for _, sub := range group.Commands() {
		// Cobra hides its help command from the list, but help is a valid topic.
		if sub.IsAvailableCommand() || sub.Name() == "help" {
			valid = append(valid, sub.Name())
		}
	}
	return fmt.Errorf("unknown command %q for %q; valid subcommands: %s",
		names[0], group.CommandPath(), strings.Join(valid, ", "))
}

// leadingNames returns the arguments of args up to the first flag, without an
// empty string or a lone "-". Cobra never takes either as a command name.
func leadingNames(args []string) []string {
	var names []string
	for _, arg := range args {
		if arg == "" || arg == "-" {
			continue
		}
		if strings.HasPrefix(arg, "-") {
			break
		}
		names = append(names, arg)
	}
	return names
}

// beforeDash returns the positional arguments of cmd that come before "--".
// A name after "--" is an argument, not a command name.
func beforeDash(cmd *cobra.Command, args []string) []string {
	if dash := cmd.ArgsLenAtDash(); dash >= 0 && dash <= len(args) {
		return args[:dash]
	}
	return args
}

// isGroup reports whether cmd is a group command below root.
func isGroup(cmd *cobra.Command) bool {
	return cmd.HasParent() && cmd.HasSubCommands()
}

// helpTopicArgs is the Args check of cobra's help command. For a topic that
// names no command, cobra prints "Unknown help topic" and exits 0.
func helpTopicArgs(cmd *cobra.Command, args []string) error {
	root := cmd.Root()
	target, rest, err := root.Find(args)
	if err != nil {
		target, rest = root, args
	}
	if !target.HasSubCommands() {
		return nil
	}
	return unknownSubcommand(target, rest)
}

// groupFlagError returns the unknown-command error instead of err when a
// group command gets an unknown name before a flag it does not know, such as a
// flag of the subcommand the caller meant.
func groupFlagError(cmd *cobra.Command, err error) error {
	if !isGroup(cmd) {
		return err
	}
	if unknown := unknownSubcommand(cmd, beforeDash(cmd, cmd.Flags().Args())); unknown != nil {
		return unknown
	}
	return err
}

// initCobraCommands gives cobra's own help and completion commands the checks
// above. Cobra creates both only when it executes, and keeps a command that
// already exists.
func initCobraCommands(root *cobra.Command) {
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	for _, sub := range root.Commands() {
		switch sub.Name() {
		case "help":
			sub.Args = helpTopicArgs
		case "completion":
			sub.Args = groupArgs
			sub.RunE = runGroup
		}
	}
}
