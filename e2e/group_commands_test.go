//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shovels-ai/shovels-cli/internal/output"
)

// groupCommands lists every group command by its path below root, with the
// subcommands that its unknown-subcommand error names. The cmd package checks
// the same paths against the command tree.
var groupCommands = []struct {
	path        string
	subcommands string
}{
	{"addresses", "metrics, residents, search"},
	{"addresses metrics", "current, monthly"},
	{"cities", "coverage, get, metrics, search"},
	{"cities metrics", "current, monthly"},
	{"completion", "bash, fish, powershell, zsh"},
	{"config", "set, show"},
	{"contractors", "employees, get, metrics, permits, search"},
	{"counties", "coverage, get, metrics, search"},
	{"counties metrics", "current, monthly"},
	{"decisions", "get, search"},
	{"jurisdictions", "coverage, get, metrics, search"},
	{"jurisdictions metrics", "current, monthly"},
	{"permits", "get, search"},
	{"properties", "get, search"},
	{"states", "coverage, search"},
	{"tags", "list"},
	{"zipcodes", "coverage, search"},
}

// unknownSubcommandRun is the result the CLI must give when the argument name
// follows the group command at path and names none of its subcommands.
func unknownSubcommandRun(t *testing.T, name, path, subcommands string) CLIResult {
	t.Helper()
	msg := fmt.Sprintf("unknown command %q for %q; valid subcommands: %s", name, "shovels "+path, subcommands)
	var stderr bytes.Buffer
	output.PrintErrorTyped(&stderr, msg, 1, "client_error")
	return CLIResult{ExitCode: 1, Stderr: stderr.String()}
}

// TestGroupCommandRejectsAnUnknownSubcommand pins the JSON error and exit 1 of
// each group command that gets a name it does not have.
func TestGroupCommandRejectsAnUnknownSubcommand(t *testing.T) {
	for _, group := range groupCommands {
		t.Run(group.path, func(t *testing.T) {
			want := unknownSubcommandRun(t, "foo", group.path, group.subcommands)

			got := runCLI(t, append(strings.Fields(group.path), "foo")...)

			if got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

// TestUnknownSubcommandErrorWinsOverTrailingFlags pins that a help flag or a
// flag of the intended subcommand does not hide the unknown name.
func TestUnknownSubcommandErrorWinsOverTrailingFlags(t *testing.T) {
	cases := []struct {
		args        []string
		name        string
		path        string
		subcommands string
	}{
		{[]string{"cities", "serch", "-q", "Miami"}, "serch", "cities", "coverage, get, metrics, search"},
		{[]string{"cities", "--limit", "5", "serch"}, "serch", "cities", "coverage, get, metrics, search"},
		{[]string{"cities", "serch", "--limit"}, "serch", "cities", "coverage, get, metrics, search"},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			want := unknownSubcommandRun(t, tc.name, tc.path, tc.subcommands)

			got := runCLI(t, tc.args...)

			if got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

// TestGroupCommandWithNoSubcommandPrintsItsHelp pins that a group command
// alone, with only flags, or followed by help prints the same help as with
// --help and exits 0.
func TestGroupCommandWithNoSubcommandPrintsItsHelp(t *testing.T) {
	cases := [][]string{{}, {"--limit", "5"}, {"help"}}
	for _, group := range groupCommands {
		for _, tail := range cases {
			args := append(strings.Fields(group.path), tail...)
			t.Run(strings.Join(args, " "), func(t *testing.T) {
				want := runCLI(t, append(strings.Fields(group.path), "--help")...)

				got := runCLI(t, args...)

				if got != want {
					t.Errorf("got %+v, want the --help result %+v", got, want)
				}
			})
		}
	}
}

// TestGroupHelpReadsNoConfig pins that group help runs none of the root's
// pre-run work: a malformed config file changes nothing.
func TestGroupHelpReadsNoConfig(t *testing.T) {
	configHome := t.TempDir()
	configDir := filepath.Join(configHome, "shovels")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("create the config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), []byte("api_key: [unclosed\n"), 0o600); err != nil {
		t.Fatalf("write the malformed config: %v", err)
	}
	for _, args := range [][]string{{"cities"}, {"cities", "-h"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			want := runCLI(t, "cities", "--help")

			got := runCLIWithEnv(t, []string{"XDG_CONFIG_HOME=" + configHome}, args...)

			if got != want {
				t.Errorf("got %+v, want the cities --help result %+v", got, want)
			}
		})
	}
}

// TestKnownSubcommandWithHelpPrintsItsHelp pins that the check leaves a valid
// subcommand path to cobra.
func TestKnownSubcommandWithHelpPrintsItsHelp(t *testing.T) {
	got := runCLI(t, "cities", "search", "--help")

	if got.ExitCode != 0 || got.Stderr != "" || !strings.Contains(got.Stdout, "shovels cities search [flags]") {
		t.Errorf("got %+v, want the help of cities search with exit 0", got)
	}
}

// TestHelpFlagBeforeAValidSubcommandPrintsTheGroupHelp pins that a valid name
// after --help is not reported as unknown.
func TestHelpFlagBeforeAValidSubcommandPrintsTheGroupHelp(t *testing.T) {
	want := runCLI(t, "cities", "--help")

	got := runCLI(t, "cities", "--help", "search")

	if got != want {
		t.Errorf("got %+v, want the cities --help result %+v", got, want)
	}
}

// TestHelpTopicWithAnUnknownNameIsRejected pins that both help forms check the
// path of their topic.
func TestHelpTopicWithAnUnknownNameIsRejected(t *testing.T) {
	cases := [][]string{
		{"cities", "help", "serch"},
		{"help", "cities", "serch"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			want := unknownSubcommandRun(t, "serch", "cities", "coverage, get, metrics, search")

			got := runCLI(t, args...)

			if got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

// TestValidPathAfterALeadingHelpFlagIsNotRejected pins that a help flag before
// a valid path leaves the path to cobra.
func TestValidPathAfterALeadingHelpFlagIsNotRejected(t *testing.T) {
	cases := [][]string{
		{"--help", "contractors", "permits"},
		{"-h", "contractors", "permits"},
		{"help", "cities", "search"},
		{"cities", "-hq", "search", "Miami"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			got := runCLI(t, args...)

			if got.ExitCode != 0 || got.Stderr != "" || got.Stdout == "" {
				t.Errorf("got %+v, want help on stdout with exit 0", got)
			}
		})
	}
}

// TestUnknownRootHelpTopicIsRejected pins that "shovels help" with a topic that
// names no command gives the JSON error and exit 1, and that the error names
// help as a valid topic.
func TestUnknownRootHelpTopicIsRejected(t *testing.T) {
	cases := [][]string{
		{"help", "serch"},
		{"help", "--", "serch"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			got := runCLI(t, args...)

			var payload output.ErrorPayload
			if err := json.Unmarshal([]byte(got.Stderr), &payload); err != nil {
				t.Fatalf("stderr is not a JSON error: %v\n%+v", err, got)
			}
			if got.ExitCode != 1 || got.Stdout != "" || payload.ErrorType != "client_error" ||
				!strings.HasPrefix(payload.Error, `unknown command "serch" for "shovels"; valid subcommands: addresses, `) ||
				!strings.Contains(payload.Error, ", help, ") {
				t.Errorf("got %+v, want the unknown-command JSON error for serch, with help listed, and exit 1", got)
			}
		})
	}
}

// TestNamesAfterTheFlagTerminatorAreNotChecked pins that the check stops at
// "--", as cobra's command search does.
func TestNamesAfterTheFlagTerminatorAreNotChecked(t *testing.T) {
	cases := [][]string{
		{"--", "cities", "foo"},
		{"cities", "--", "metrics", "foo"},
		{"help", "--", "cities", "--limit", "5", "search"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			got := runCLI(t, args...)

			if got.ExitCode != 0 || got.Stderr != "" || got.Stdout == "" {
				t.Errorf("got %+v, want help on stdout with exit 0", got)
			}
		})
	}
}

// TestEmptyOrDashArgumentIsNotACommandName pins that an empty argument, such as
// an empty shell variable, or a lone "-" neither hides an unknown name nor
// becomes one.
func TestEmptyOrDashArgumentIsNotACommandName(t *testing.T) {
	cases := [][]string{
		{"", "cities", "serch"},
		{"cities", "", "serch"},
		{"-", "cities", "serch"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			want := unknownSubcommandRun(t, "serch", "cities", "coverage, get, metrics, search")

			got := runCLI(t, args...)

			if got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

// TestValidPathWithAnEmptyOrDashArgumentRuns pins that an empty argument or a
// lone "-" inside a valid path leaves the command to run.
func TestValidPathWithAnEmptyOrDashArgumentRuns(t *testing.T) {
	for _, arg := range []string{"", "-"} {
		t.Run(fmt.Sprintf("%q", arg), func(t *testing.T) {
			got := runCLI(t, "cities", arg, "search", "-q", "Miami", "--dry-run")

			if got.ExitCode != 0 || got.Stderr != "" || !strings.Contains(got.Stdout, "/cities/search") {
				t.Errorf("got %+v, want the dry-run request of cities search with exit 0", got)
			}
		})
	}
}
