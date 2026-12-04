//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// freePlanPage mimics a search for a free API key: the first 10 records, a
// null cursor, and the headers that say more records match.
func freePlanPage(w http.ResponseWriter, r *http.Request) {
	items := make([]string, 10)
	for i := range items {
		items[i] = fmt.Sprintf(`{"id":"permit_%d"}`, i)
	}
	w.Header().Set("X-Result-Limit", "10")
	w.Header().Set("X-Result-Truncated", "true")
	fmt.Fprintf(w, `{"items":[%s],"next_cursor":null}`, strings.Join(items, ","))
}

// runFreePlanSearch runs permits search with the default --limit against a
// free-plan page.
func runFreePlanSearch(t *testing.T) CLIResult {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(freePlanPage))
	t.Cleanup(srv.Close)
	return runCLIWithEnv(t, withIsolatedConfig(t),
		"--base-url", srv.URL,
		"permits", "search",
		"--geo-id", "90210",
		"--permit-from", "2024-01-01",
		"--permit-to", "2024-12-31",
	)
}

// TestFreeResultLimitMarksEnvelopeTruncated checks that a search the free
// plan cut exits 0 and marks the envelope as truncated.
func TestFreeResultLimitMarksEnvelopeTruncated(t *testing.T) {
	result := runFreePlanSearch(t)

	parsed := parseEnvelope(t, result.Stdout)
	got := []any{result.ExitCode, parsed.Meta["count"], parsed.Meta["has_more"], parsed.Meta["result_limit"], parsed.Meta["result_truncated"]}
	want := []any{0, float64(10), false, float64(10), true}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("expected (exit, count, has_more, result_limit, result_truncated)=%v, got %v; stderr: %s", want, got, result.Stderr)
	}
}

// TestFreeResultLimitWritesUpgradeNotice checks that a search the free plan
// cut tells the user on stderr, with the upgrade link.
func TestFreeResultLimitWritesUpgradeNotice(t *testing.T) {
	result := runFreePlanSearch(t)

	want := "The free plan returns the first 10 records of a result, and more records match. " +
		"Upgrade to get every record: https://app.shovels.ai/account?tab=subscription\n"
	if result.Stderr != want {
		t.Errorf("expected stderr %q, got %q", want, result.Stderr)
	}
}

// freeLimitMetaKeys are the meta entries that mark a result the free plan cut.
var freeLimitMetaKeys = map[string]bool{"result_limit": true, "result_truncated": true}

// TestSchemaDocumentsFreeResultLimit checks that --schema lists both free
// limit keys in meta_fields and field_index on a command that costs credits.
// It lists neither on a credit-exempt command or on a single-row query.
func TestSchemaDocumentsFreeResultLimit(t *testing.T) {
	tests := []struct {
		command []string
		want    []bool
	}{
		{command: []string{"permits", "search"}, want: []bool{true, true, true, true}},
		{command: []string{"tags", "list"}, want: []bool{false, false, false, false}},
		{command: []string{"cities", "metrics", "current"}, want: []bool{false, false, false, false}},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.command, " "), func(t *testing.T) {
			out := parseSchema(t, mustSchema(t, nil, tt.command...))

			index := fieldIndexSet(out)
			_, limitField := out.MetaFields["result_limit"]
			_, truncatedField := out.MetaFields["result_truncated"]
			got := []bool{limitField, truncatedField, index["meta.result_limit"], index["meta.result_truncated"]}
			if fmt.Sprint(got) != fmt.Sprint(tt.want) {
				t.Errorf("expected (meta_fields result_limit, result_truncated, field_index result_limit, result_truncated)=%v, got %v", tt.want, got)
			}
		})
	}
}
