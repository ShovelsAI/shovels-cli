//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unknownSerchInCities is the error of the cities group for the name serch.
const unknownSerchInCities = `{"error":"unknown command \"serch\" for \"shovels cities\"; valid subcommands: coverage, get, metrics, search","code":1,"error_type":"client_error"}` + "\n"

// TestGroupCommandRejectsAnUnknownName pins the JSON error and exit 1 for a
// name that is not a subcommand, wherever it stands among the arguments.
func TestGroupCommandRejectsAnUnknownName(t *testing.T) {
	cases := []struct {
		args       []string
		wantStderr string
	}{
		{[]string{"cities", "foo"}, `{"error":"unknown command \"foo\" for \"shovels cities\"; valid subcommands: coverage, get, metrics, search","code":1,"error_type":"client_error"}` + "\n"},
		{[]string{"cities", "serch", "-q", "Miami"}, unknownSerchInCities},
		{[]string{"cities", "--limit", "5", "serch"}, unknownSerchInCities},
		{[]string{"", "cities", "serch"}, unknownSerchInCities},
		{[]string{"cities", "-", "serch"}, unknownSerchInCities},
		{[]string{"cities", "help", "serch"}, unknownSerchInCities},
		{[]string{"cities", "help", "metrics", "currnt"}, `{"error":"unknown command \"currnt\" for \"shovels cities metrics\"; valid subcommands: current, monthly","code":1,"error_type":"client_error"}` + "\n"},
		{[]string{"help", "cities", "serch"}, unknownSerchInCities},
		{[]string{"help", "cities", "serch", "--"}, unknownSerchInCities},
		{[]string{"help", "cities", "serch", "-q", "Miami"}, unknownSerchInCities},
		{[]string{"help", "serch"}, `{"error":"unknown command \"serch\" for \"shovels\"","code":1,"error_type":"client_error"}` + "\n"},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			want := CLIResult{ExitCode: 1, Stderr: tc.wantStderr}

			got := runCLI(t, tc.args...)

			if got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

// TestHelpFlagWinsOverAnUnknownName pins that a help flag next to an unknown
// name prints the help of the group with exit 0, as on main.
func TestHelpFlagWinsOverAnUnknownName(t *testing.T) {
	want := runCLI(t, "cities", "--help")

	got := runCLI(t, "cities", "serch", "--help")

	if got != want || got.ExitCode != 0 {
		t.Errorf("got %+v, want the exit-0 cities --help result %+v", got, want)
	}
}

// TestGroupCommandWithoutASubcommandPrintsItsHelp pins that a group command
// without a subcommand name prints the same help as with --help, with exit 0.
func TestGroupCommandWithoutASubcommandPrintsItsHelp(t *testing.T) {
	cases := []struct {
		args  []string
		group string
	}{
		{[]string{"cities"}, "cities"},
		{[]string{"config", "--limit", "5"}, "config"},
		{[]string{"cities", "help"}, "cities"},
		{[]string{"cities", "help", "search"}, "cities"},
		{[]string{"cities", ""}, "cities"},
		{[]string{"cities", "-"}, "cities"},
		{[]string{"cities", "--", "foo"}, "cities"},
		{[]string{"completion"}, "completion"},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			want := runCLI(t, append(strings.Fields(tc.group), "--help")...)

			got := runCLI(t, tc.args...)

			if got != want {
				t.Errorf("got %+v, want the %s --help result %+v", got, tc.group, want)
			}
		})
	}
}

// TestGroupHelpReadsNoConfig pins that a group command prints its help without
// the root's pre-run work: a malformed config file changes nothing.
func TestGroupHelpReadsNoConfig(t *testing.T) {
	configHome := t.TempDir()
	configDir := filepath.Join(configHome, "shovels")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("create the config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), []byte("api_key: [unclosed\n"), 0o600); err != nil {
		t.Fatalf("write the malformed config: %v", err)
	}
	want := runCLI(t, "cities", "--help")

	got := runCLIWithEnv(t, []string{"XDG_CONFIG_HOME=" + configHome}, "cities")

	if got != want {
		t.Errorf("got %+v, want the cities --help result %+v", got, want)
	}
}

// TestValidCommandPathIsNotRejected pins that a path that names a command still
// runs that command when a bundled help flag, an empty argument or a lone "-"
// stands in it, or when it is the topic of help.
func TestValidCommandPathIsNotRejected(t *testing.T) {
	cases := []struct {
		args []string
		same []string
	}{
		{[]string{"cities", "-hq", "search", "Miami"}, []string{"cities", "search", "--help"}},
		{[]string{"cities", "", "search", "-q", "Miami", "--dry-run"}, []string{"cities", "search", "-q", "Miami", "--dry-run"}},
		{[]string{"cities", "-", "search", "-q", "Miami", "--dry-run"}, []string{"cities", "search", "-q", "Miami", "--dry-run"}},
		{[]string{"help", "cities", "get", "some-geo-id"}, []string{"cities", "get", "--help"}},
		{[]string{"help", "--", "cities", "--limit", "5"}, []string{"cities", "--help"}},
		{[]string{"help", "cities", "--help"}, []string{"help", "--help"}},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			want := runCLI(t, tc.same...)

			got := runCLI(t, tc.args...)

			if got != want || got.ExitCode != 0 {
				t.Errorf("got %+v, want the exit-0 result of %v %+v", got, tc.same, want)
			}
		})
	}
}
