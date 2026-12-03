package cmd

import (
	"encoding/json"
	"net/url"
	"os"
	"strings"

	"github.com/shovels-ai/shovels-cli/internal/client"
	"github.com/shovels-ai/shovels-cli/internal/output"
	"github.com/spf13/cobra"
)

// runGeoGet returns a cobra RunE that fetches one geography's details from
// endpoint, which takes the positional GEO_ID as its geo_id query parameter.
// The endpoint returns a single object and is credit-exempt, so the object is
// the envelope's data and meta stays empty.
func runGeoGet(endpoint string) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		if handled, err := handleSchemaFlag(cmd, commandPathFromCobra(cmd)); handled {
			return err
		}

		// An empty GEO_ID is what the documented search-then-get pipeline
		// passes when the search fails, so it stops before any request.
		if args[0] == "" {
			output.PrintErrorTyped(os.Stderr, "GEO_ID must not be empty", 1, client.ErrorTypeValidation)
			return &exitError{code: 1}
		}

		// The client drops the endpoint path from a base URL with a query or a
		// fragment, so neither mode could show or send the intended request.
		// The messages leave the URL out, because its query can hold a credential.
		baseURL := ResolvedConfig().BaseURL
		if strings.Contains(baseURL, "?") {
			output.PrintErrorTyped(os.Stderr, "base URL must not contain a query string", 1, client.ErrorTypeValidation)
			return &exitError{code: 1}
		}
		if strings.Contains(baseURL, "#") {
			output.PrintErrorTyped(os.Stderr, "base URL must not contain a fragment", 1, client.ErrorTypeValidation)
			return &exitError{code: 1}
		}
		// A URL without a host, such as "http:/user:pass@host", parses its
		// credential as a path. The message leaves out the input and the parse
		// error, because both can hold the credential.
		if parsed, err := url.Parse(baseURL); err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			output.PrintErrorTyped(os.Stderr, "base URL must be an http or https URL with a host", 1, client.ErrorTypeValidation)
			return &exitError{code: 1}
		}

		q := url.Values{"geo_id": {args[0]}}

		if _, err := validateTimeout(cmd); err != nil {
			return err
		}

		if isDryRun(cmd) {
			return printDryRunAsSent(cmd, endpoint, q)
		}

		cl, err := newClientFromFlags(cmd)
		if err != nil {
			return err
		}

		resp, err := cl.Get(cmd.Context(), endpoint, q)
		if err != nil {
			return handleAPIError(err)
		}

		var details json.RawMessage
		if err := json.Unmarshal(resp.Body, &details); err != nil {
			output.PrintErrorTyped(os.Stderr, "failed to parse API response", 1, client.ErrorTypeClient)
			return &exitError{code: 1}
		}

		return output.PrintSingle(cmd.OutOrStdout(), details, resp.Credits)
	}
}

// newGeoGetCmd builds a `get GEO_ID` subcommand that reads one geography's
// details from endpoint.
func newGeoGetCmd(endpoint, short, long string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get GEO_ID",
		Short: short,
		Long:  long,
		Args:  exactArgsUnlessSchema(1),
		Annotations: map[string]string{
			AnnotationRequiresAuth: "true",
		},
		RunE: runGeoGet(endpoint),
	}
	registerSchemaFlag(cmd)
	return cmd
}
