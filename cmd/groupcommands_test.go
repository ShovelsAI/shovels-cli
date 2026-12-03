package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/shovels-ai/shovels-cli/internal/output"
	"github.com/spf13/cobra"
)

// groupCommands lists every group command by its path below root, with the
// subcommands that its unknown-subcommand error names.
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

// cliBuild holds the CLI binary that the subprocess tests share. TestMain
// removes its directory.
var cliBuild struct {
	once   sync.Once
	dir    string
	binary string
	err    error
}

// TestMain runs the package's tests and removes the shared CLI build.
func TestMain(m *testing.M) {
	code := m.Run()
	if cliBuild.dir != "" {
		os.RemoveAll(cliBuild.dir)
	}
	os.Exit(code)
}

// cliBinary compiles the shovels binary from the module root on first use and
// returns its path.
func cliBinary(t *testing.T) string {
	t.Helper()
	cliBuild.once.Do(func() {
		cliBuild.dir, cliBuild.err = os.MkdirTemp("", "shovels-cmd-*")
		if cliBuild.err != nil {
			return
		}
		cliBuild.binary = filepath.Join(cliBuild.dir, "shovels")
		if runtime.GOOS == "windows" {
			cliBuild.binary += ".exe"
		}
		// VCS stamping needs readable git metadata, which a copy of the tree can lack.
		out, err := exec.Command("go", "build", "-buildvcs=false", "-o", cliBuild.binary, "..").CombinedOutput()
		if err != nil {
			cliBuild.err = fmt.Errorf("%v\n%s", err, out)
		}
	})
	if cliBuild.err != nil {
		t.Fatalf("build the CLI: %v", cliBuild.err)
	}
	return cliBuild.binary
}

// cliRun is the observable result of one CLI subprocess.
type cliRun struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

// runCLIBinary runs the CLI with a scratch HOME, so no config file of the
// machine that runs the test changes the result.
func runCLIBinary(t *testing.T, args ...string) cliRun {
	t.Helper()
	return runCLIBinaryInHome(t, t.TempDir(), args...)
}

// runCLIBinaryInHome runs the CLI with home as HOME.
func runCLIBinaryInHome(t *testing.T, home string, args ...string) cliRun {
	t.Helper()
	cmd := exec.Command(cliBinary(t), args...)
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()

	run := cliRun{Stdout: stdout.String(), Stderr: stderr.String()}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		run.ExitCode = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run the CLI: %v", err)
	}
	return run
}

// unknownSubcommandRun is the result the CLI must give when the argument name
// follows the group command at path and names none of its subcommands.
func unknownSubcommandRun(t *testing.T, name, path, subcommands string) cliRun {
	t.Helper()
	msg := fmt.Sprintf("unknown command %q for %q; valid subcommands: %s", name, "shovels "+path, subcommands)
	var stderr bytes.Buffer
	output.PrintErrorTyped(&stderr, msg, 1, "client_error")
	return cliRun{ExitCode: 1, Stderr: stderr.String()}
}

// TestGroupCommandRejectsAnUnknownSubcommand pins the JSON error and exit 1 of
// each group command that gets a name it does not have.
func TestGroupCommandRejectsAnUnknownSubcommand(t *testing.T) {
	for _, group := range groupCommands {
		t.Run(group.path, func(t *testing.T) {
			want := unknownSubcommandRun(t, "foo", group.path, group.subcommands)

			got := runCLIBinary(t, append(strings.Fields(group.path), "foo")...)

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

			got := runCLIBinary(t, tc.args...)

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
				want := runCLIBinary(t, append(strings.Fields(group.path), "--help")...)

				got := runCLIBinary(t, args...)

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
	home := t.TempDir()
	configDir := filepath.Join(home, ".config", "shovels")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("create the config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), []byte("api_key: [unclosed\n"), 0o600); err != nil {
		t.Fatalf("write the malformed config: %v", err)
	}
	for _, args := range [][]string{{"cities"}, {"cities", "-h"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			want := runCLIBinary(t, "cities", "--help")

			got := runCLIBinaryInHome(t, home, args...)

			if got != want {
				t.Errorf("got %+v, want the cities --help result %+v", got, want)
			}
		})
	}
}

// TestKnownSubcommandWithHelpPrintsItsHelp pins that the check leaves a valid
// subcommand path to cobra.
func TestKnownSubcommandWithHelpPrintsItsHelp(t *testing.T) {
	got := runCLIBinary(t, "cities", "search", "--help")

	if got.ExitCode != 0 || got.Stderr != "" || !strings.Contains(got.Stdout, "shovels cities search [flags]") {
		t.Errorf("got %+v, want the help of cities search with exit 0", got)
	}
}

// TestHelpFlagBeforeAValidSubcommandPrintsTheGroupHelp pins that a valid name
// after --help is not reported as unknown.
func TestHelpFlagBeforeAValidSubcommandPrintsTheGroupHelp(t *testing.T) {
	want := runCLIBinary(t, "cities", "--help")

	got := runCLIBinary(t, "cities", "--help", "search")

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

			got := runCLIBinary(t, args...)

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
			got := runCLIBinary(t, args...)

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
			got := runCLIBinary(t, args...)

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
			got := runCLIBinary(t, args...)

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

			got := runCLIBinary(t, args...)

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
			got := runCLIBinary(t, "cities", arg, "search", "-q", "Miami", "--dry-run")

			if got.ExitCode != 0 || got.Stderr != "" || !strings.Contains(got.Stdout, "/cities/search") {
				t.Errorf("got %+v, want the dry-run request of cities search with exit 0", got)
			}
		})
	}
}

// TestGroupCommandsListEveryGroupCommand keeps groupCommands complete, so a
// group command added later gets the cases above.
func TestGroupCommandsListEveryGroupCommand(t *testing.T) {
	rootCmd.InitDefaultHelpCmd()
	rootCmd.InitDefaultCompletionCmd()
	var listed []string
	for _, group := range groupCommands {
		listed = append(listed, group.path)
	}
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
	if !slices.Equal(found, listed) {
		t.Errorf("group commands in the tree %v, listed %v", found, listed)
	}
}
