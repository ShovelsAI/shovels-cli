//go:build e2e

package e2e

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// geoGetCase is one geography's get command, the endpoint it must reach, and
// that endpoint's 200 example from the pinned OpenAPI spec.
type geoGetCase struct {
	geo      string
	endpoint string
	idType   string
	body     string
}

// geoGetCases lists the three geography get commands.
var geoGetCases = []geoGetCase{
	{
		geo: "cities", endpoint: "/cities", idType: "city geo_id",
		body: `{"geo_id":"Q2l0eV8xMjM0NQ","name":"SAN FRANCISCO, CA","state":"CA","counties":{"SAN FRANCISCO":"Q291bnR5XzEyMzQ"},"jurisdictions":{"SAN FRANCISCO":"SnVyaXNkaWN0aW9uXzEyMzQ"},"zipcodes":["94102","94103","94104","94105"]}`,
	},
	{
		geo: "counties", endpoint: "/counties", idType: "county geo_id",
		body: `{"geo_id":"Q291bnR5XzEyMzQ1","name":"SAN FRANCISCO, CA","state":"CA","cities":{"SAN FRANCISCO":"Q2l0eV8xMjM0NQ","SAN RAMON":"Q2l0eV8yMzQ1Ng"},"jurisdictions":{"SAN FRANCISCO":"SnVyaXNkaWN0aW9uXzEyMzQ1"},"zipcodes":["94102","94103","94104"]}`,
	},
	{
		geo: "jurisdictions", endpoint: "/jurisdictions", idType: "jurisdiction geo_id",
		body: `{"geo_id":"SnVyaXNkaWN0aW9uXzEyMzQ1","name":"SAN FRANCISCO, CA","state":"CA","cities":{"SAN FRANCISCO":"Q2l0eV8xMjM0NQ","SAN RAMON":"Q2l0eV8yMzQ1Ng"},"counties":{"SAN FRANCISCO":"Q291bnR5XzEyMzQ1"},"zipcodes":["94102","94103","94104"]}`,
	},
}

// cityDetailsBody is the cities endpoint's 200 example, for cases that run
// one command.
var cityDetailsBody = geoGetCases[0].body

// geoGetRequest records the path and query of the one request a stub answered.
type geoGetRequest struct {
	path  string
	query map[string][]string
}

// makeGeoDetailsHandler returns a handler that answers every request with
// status and body, and records each request it receives.
func makeGeoDetailsHandler(status int, body string) (http.Handler, *[]geoGetRequest) {
	requests := &[]geoGetRequest{}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, geoGetRequest{path: r.URL.Path, query: r.URL.Query()})
		w.WriteHeader(status)
		w.Write([]byte(body))
	})
	return handler, requests
}

// --- Happy paths ---

// TestGeoGetSendsGeoIDToItsEndpoint verifies each get command sends one
// request to its details endpoint with the positional GEO_ID as geo_id.
func TestGeoGetSendsGeoIDToItsEndpoint(t *testing.T) {
	for _, tc := range geoGetCases {
		t.Run(tc.geo, func(t *testing.T) {
			handler, requests := makeGeoDetailsHandler(http.StatusOK, tc.body)
			srv := httptest.NewServer(handler)
			defer srv.Close()

			result := runCLIWithEnv(t, withIsolatedConfig(t), "--base-url", srv.URL, tc.geo, "get", "GEO123")

			want := []geoGetRequest{{path: tc.endpoint, query: map[string][]string{"geo_id": {"GEO123"}}}}
			if result.ExitCode != 0 {
				t.Fatalf("expected exit 0, got %d; stderr: %s", result.ExitCode, result.Stderr)
			}
			if !reflect.DeepEqual(*requests, want) {
				t.Errorf("expected requests %+v, got %+v", want, *requests)
			}
		})
	}
}

// TestGeoGetPrintsTheDetailsObjectAsData verifies the API's details object is
// the envelope's data, unchanged, beside an empty meta: the endpoints are
// credit-exempt and return one object.
func TestGeoGetPrintsTheDetailsObjectAsData(t *testing.T) {
	for _, tc := range geoGetCases {
		t.Run(tc.geo, func(t *testing.T) {
			handler, _ := makeGeoDetailsHandler(http.StatusOK, tc.body)
			srv := httptest.NewServer(handler)
			defer srv.Close()

			result := runCLIWithEnv(t, withIsolatedConfig(t), "--base-url", srv.URL, tc.geo, "get", "GEO123")

			var got, want map[string]any
			if err := json.Unmarshal([]byte(result.Stdout), &got); err != nil {
				t.Fatalf("stdout is not valid JSON: %v\nstdout: %s", err, result.Stdout)
			}
			if err := json.Unmarshal([]byte(`{"data":`+tc.body+`,"meta":{}}`), &want); err != nil {
				t.Fatalf("expected envelope is not valid JSON: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("expected %v, got %v", want, got)
			}
		})
	}
}

// TestDryRunGeoGet verifies --dry-run prints the details request with geo_id
// as its only parameter and sends nothing.
func TestDryRunGeoGet(t *testing.T) {
	for _, tc := range geoGetCases {
		t.Run(tc.geo, func(t *testing.T) {
			handler, requests := makeGeoDetailsHandler(http.StatusOK, tc.body)
			srv := httptest.NewServer(handler)
			defer srv.Close()

			result := runCLIWithEnv(t, withIsolatedConfig(t), "--base-url", srv.URL, tc.geo, "get", "GEO123", "--dry-run")

			want := dryRunOutput{Method: "GET", URL: srv.URL + tc.endpoint, Params: map[string]any{"geo_id": "GEO123"}}
			if result.ExitCode != 0 {
				t.Fatalf("expected exit 0, got %d; stderr: %s", result.ExitCode, result.Stderr)
			}
			if got := parseDryRun(t, result.Stdout); !reflect.DeepEqual(got, want) {
				t.Errorf("expected %+v, got %+v", want, got)
			}
			if len(*requests) != 0 {
				t.Errorf("--dry-run should send no request, sent %d", len(*requests))
			}
		})
	}
}

// TestDryRunGeoGetOmitsTheBaseURLPassword verifies the preview drops the user
// and password of a saved base URL, so --dry-run never prints a credential.
func TestDryRunGeoGetOmitsTheBaseURLPassword(t *testing.T) {
	env := withIsolatedConfig(t)
	runCLIWithEnv(t, env, "config", "set", "base-url", "https://demo:synthetic-pass-123@custom.api.example/v2")

	result := runCLIWithEnv(t, env, "cities", "get", "GEO123", "--dry-run")

	if result.ExitCode != 0 {
		t.Fatalf("expected exit 0, got %d; stderr: %s", result.ExitCode, result.Stderr)
	}
	if got := parseDryRun(t, result.Stdout).URL; got != "https://custom.api.example/v2/cities" {
		t.Errorf("expected https://custom.api.example/v2/cities, got %q", got)
	}
}

// TestGeoGetRejectsAMalformedBaseURLWithoutPrintingIt verifies a saved base
// URL with no host, here a missing slash, fails with a fixed message. Go
// parses the user part of such a URL as a path, so its password would
// otherwise reach the preview.
func TestGeoGetRejectsAMalformedBaseURLWithoutPrintingIt(t *testing.T) {
	env := withIsolatedConfig(t)
	runCLIWithEnv(t, env, "config", "set", "base-url", "http:/demo:synthetic-pass-456@custom.api.example/v2")

	result := runCLIWithEnv(t, env, "cities", "get", "GEO123", "--dry-run")

	want := errorPayload{Error: "base URL must be an http or https URL with a host", Code: 1, ErrorType: "validation_error"}
	if result.ExitCode != 1 {
		t.Fatalf("expected exit 1, got %d; stdout: %s", result.ExitCode, result.Stdout)
	}
	if got := parseStderrError(t, result.Stderr); got != want {
		t.Errorf("expected %+v, got %+v", want, got)
	}
	if result.Stdout != "" {
		t.Errorf("expected no stdout, got %q", result.Stdout)
	}
}

// TestDryRunGeoGetMatchesTheSentURLWithATrailingSlash verifies the preview
// URL equals the URL the command sends when --base-url ends in a slash.
func TestDryRunGeoGetMatchesTheSentURLWithATrailingSlash(t *testing.T) {
	handler, requests := makeGeoDetailsHandler(http.StatusOK, cityDetailsBody)
	srv := httptest.NewServer(handler)
	defer srv.Close()
	env := withIsolatedConfig(t)

	preview := runCLIWithEnv(t, env, "--base-url", srv.URL+"/", "cities", "get", "GEO123", "--dry-run")
	sent := runCLIWithEnv(t, env, "--base-url", srv.URL+"/", "cities", "get", "GEO123")

	if preview.ExitCode != 0 || sent.ExitCode != 0 {
		t.Fatalf("expected exit 0 twice, got %d and %d; stderr: %s %s", preview.ExitCode, sent.ExitCode, preview.Stderr, sent.Stderr)
	}
	if len(*requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(*requests))
	}
	if got, want := parseDryRun(t, preview.Stdout).URL, srv.URL+(*requests)[0].path; got != want {
		t.Errorf("expected preview URL %q, the URL sent, got %q", want, got)
	}
}

// TestGeoGroupHelpListsGet verifies each geography's own help names get.
func TestGeoGroupHelpListsGet(t *testing.T) {
	for _, tc := range geoGetCases {
		t.Run(tc.geo, func(t *testing.T) {
			out := helpText(t, tc.geo)

			if !strings.Contains(out, "\n  get ") {
				t.Errorf("%s --help should list the get subcommand, got:\n%s", tc.geo, out)
			}
		})
	}
}

// TestGeoGroupHelpShowsTheObjectPathOfGet verifies each geography's own help
// gives the jq path of get's single-object data, beside the array envelope of
// its other subcommands.
func TestGeoGroupHelpShowsTheObjectPathOfGet(t *testing.T) {
	for _, tc := range geoGetCases {
		t.Run(tc.geo, func(t *testing.T) {
			out := helpText(t, tc.geo)

			assertContainsAll(t, out, tc.geo+" --help", `{"data": {...}, "meta": {}}`, `jq -r '.data.name'`)
		})
	}
}

// TestGeoGetHelpStatesItsIDType verifies each get help names the geo_id type
// it takes and the search command that resolves one.
func TestGeoGetHelpStatesItsIDType(t *testing.T) {
	for _, tc := range geoGetCases {
		t.Run(tc.geo, func(t *testing.T) {
			out := helpText(t, tc.geo, "get")

			assertContainsAll(t, out, tc.geo+" get --help", tc.idType, "shovels "+tc.geo+" search")
		})
	}
}

// --- Edge cases ---

// TestGeoGetHelpPipelineYieldsNoGeoIDForAZeroRowSearch runs the resolve line
// of each get help against a search with no match. The line must yield an
// empty GEO_ID, which get rejects, rather than the string "null", which get
// would send as an ID.
func TestGeoGetHelpPipelineYieldsNoGeoIDForAZeroRowSearch(t *testing.T) {
	jq := requireTool(t, "jq")
	bash := requireTool(t, "bash")
	for _, tc := range geoGetCases {
		t.Run(tc.geo, func(t *testing.T) {
			handler, _ := makeGeoDetailsHandler(http.StatusOK, `{"items":[],"size":0,"next_cursor":null}`)
			srv := httptest.NewServer(handler)
			defer srv.Close()
			resolve := helpLine(t, "GEO=$(shovels "+tc.geo+" search", tc.geo, "get")
			script := strings.Replace(resolve, "shovels ", `"$SHOVELS" --base-url "$STUB" `, 1) + `; printf %s "$GEO"`

			cmd := exec.Command(bash, "-c", script)
			cmd.Env = append(withIsolatedConfig(t), "SHOVELS="+binaryPath, "STUB="+srv.URL, "PATH="+filepath.Dir(jq)+":/usr/bin:/bin")
			out, err := cmd.Output()

			if err != nil {
				t.Fatalf("pipeline %q failed: %v", resolve, err)
			}
			if string(out) != "" {
				t.Errorf("pipeline %q should yield an empty GEO_ID, got %q", resolve, out)
			}
		})
	}
}

// requireTool returns the path of an executable a shell-pipeline test runs.
// CI sets CI and its runners carry the tool, so a missing tool fails there.
// A local run without it skips, which keeps the e2e suite free of extra
// prerequisites.
func requireTool(t *testing.T, name string) string {
	t.Helper()

	path, err := exec.LookPath(name)
	if err == nil {
		return path
	}
	if os.Getenv("CI") != "" {
		t.Fatalf("%s is required in CI: %v", name, err)
	}
	t.Skipf("%s is not on PATH: %v", name, err)
	return ""
}

// TestGeoGetHelpExampleSendsAHyphenLeadingGeoID runs the get line of each
// get help with a geo_id that starts with "-", which base64url IDs can. The
// line must send the ID rather than fail on it as an unknown flag.
func TestGeoGetHelpExampleSendsAHyphenLeadingGeoID(t *testing.T) {
	bash := requireTool(t, "bash")
	for _, tc := range geoGetCases {
		t.Run(tc.geo, func(t *testing.T) {
			handler, requests := makeGeoDetailsHandler(http.StatusOK, tc.body)
			srv := httptest.NewServer(handler)
			defer srv.Close()
			getLine := helpLine(t, "shovels "+tc.geo+" get -- ", tc.geo, "get")
			script := strings.Replace(getLine, "shovels ", `"$SHOVELS" --base-url "$STUB" `, 1)

			cmd := exec.Command(bash, "-c", script)
			cmd.Env = append(withIsolatedConfig(t), "SHOVELS="+binaryPath, "STUB="+srv.URL, "GEO=-8aD_ZCQmSE")
			out, err := cmd.CombinedOutput()

			want := []geoGetRequest{{path: tc.endpoint, query: map[string][]string{"geo_id": {"-8aD_ZCQmSE"}}}}
			if err != nil {
				t.Fatalf("example %q failed: %v\n%s", getLine, err, out)
			}
			if !reflect.DeepEqual(*requests, want) {
				t.Errorf("expected requests %+v, got %+v", want, *requests)
			}
		})
	}
}

// helpLine returns the first line of a command's help that starts with
// prefix once indentation is trimmed.
func helpLine(t *testing.T, prefix string, args ...string) string {
	t.Helper()

	for _, line := range strings.Split(helpText(t, args...), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), prefix) {
			return strings.TrimSpace(line)
		}
	}
	t.Fatalf("%v --help has no line starting with %q", args, prefix)
	return ""
}

// --- Error conditions ---

// TestGeoGetUnknownIDExitsOneWithTheAPIMessage verifies a 404 for an unknown
// geo_id becomes a JSON error on stderr with exit code 1 and no stdout.
func TestGeoGetUnknownIDExitsOneWithTheAPIMessage(t *testing.T) {
	handler, _ := makeGeoDetailsHandler(http.StatusNotFound, `{"detail":"No cities found."}`)
	srv := httptest.NewServer(handler)
	defer srv.Close()

	result := runCLIWithEnv(t, withIsolatedConfig(t), "--base-url", srv.URL, "cities", "get", "UNKNOWN")

	want := errorPayload{Error: "No cities found.", Code: 1, ErrorType: "validation_error"}
	if result.ExitCode != 1 {
		t.Fatalf("expected exit 1, got %d; stderr: %s", result.ExitCode, result.Stderr)
	}
	if got := parseStderrError(t, result.Stderr); got != want {
		t.Errorf("expected %+v, got %+v", want, got)
	}
	if result.Stdout != "" {
		t.Errorf("expected no stdout, got %q", result.Stdout)
	}
}

// TestGeoGetRejectsABaseURLWithAQueryOrFragment verifies a --base-url that
// carries a query string or a fragment fails with a fixed message, with and
// without --dry-run, and sends nothing. The client would drop the endpoint
// path from such a URL. The message never repeats the URL, because its query
// can hold a credential.
func TestGeoGetRejectsABaseURLWithAQueryOrFragment(t *testing.T) {
	const token = "sk-synthetic-token-123"
	cases := map[string]struct {
		suffix  string
		message string
		dryRun  bool
	}{
		"query request":    {suffix: "/v2?access_token=" + token, message: "base URL must not contain a query string"},
		"query dry-run":    {suffix: "/v2?access_token=" + token, message: "base URL must not contain a query string", dryRun: true},
		"fragment request": {suffix: "/v2#" + token, message: "base URL must not contain a fragment"},
		"fragment dry-run": {suffix: "/v2#" + token, message: "base URL must not contain a fragment", dryRun: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			handler, requests := makeGeoDetailsHandler(http.StatusOK, cityDetailsBody)
			srv := httptest.NewServer(handler)
			defer srv.Close()
			argv := []string{"--base-url", srv.URL + tc.suffix, "cities", "get", "GEO123", "--dry-run=" + strconv.FormatBool(tc.dryRun)}

			result := runCLIWithEnv(t, withIsolatedConfig(t), argv...)

			want := errorPayload{Error: tc.message, Code: 1, ErrorType: "validation_error"}
			if result.ExitCode != 1 {
				t.Fatalf("expected exit 1, got %d; stdout: %s", result.ExitCode, result.Stdout)
			}
			if got := parseStderrError(t, result.Stderr); got != want {
				t.Errorf("expected %+v, got %+v", want, got)
			}
			if strings.Contains(result.Stderr, token) {
				t.Errorf("stderr repeats the base URL's credential: %s", result.Stderr)
			}
			if result.Stdout != "" || len(*requests) != 0 {
				t.Errorf("expected no output and no request, got %q and %d requests", result.Stdout, len(*requests))
			}
		})
	}
}

// TestGeoGetRejectsAnythingButOneGeoID verifies a missing, second or empty
// GEO_ID fails before any request is sent or previewed. An empty GEO_ID is
// what the documented search pipeline passes when the search fails.
func TestGeoGetRejectsAnythingButOneGeoID(t *testing.T) {
	cases := map[string][]string{
		"none":          {},
		"two":           {"GEO1", "GEO2"},
		"empty":         {""},
		"empty dry-run": {"", "--dry-run"},
	}
	for name, ids := range cases {
		t.Run(name, func(t *testing.T) {
			handler, requests := makeGeoDetailsHandler(http.StatusOK, cityDetailsBody)
			srv := httptest.NewServer(handler)
			defer srv.Close()

			args := append([]string{"--base-url", srv.URL, "cities", "get"}, ids...)
			result := runCLIWithEnv(t, withIsolatedConfig(t), args...)

			if result.ExitCode != 1 {
				t.Errorf("expected exit 1, got %d; stderr: %s", result.ExitCode, result.Stderr)
			}
			if len(*requests) != 0 {
				t.Errorf("expected no request, sent %d", len(*requests))
			}
		})
	}
}
