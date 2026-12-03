package output

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/shovels-ai/shovels-cli/internal/client"
)

func intPtr(n int) *int { return &n }

// decodeJSONValue parses raw JSON with UseNumber so numeric literals keep
// their exact textual form and a float64 round-trip cannot mask a
// representation change.
func decodeJSONValue(t *testing.T, raw string) any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("invalid JSON %q: %v", raw, err)
	}
	return v
}

func TestPrintPaginatedEnvelopeShape(t *testing.T) {
	var buf bytes.Buffer
	PrintPaginated(&buf, io.Discard, &client.PaginatedResult{
		Items:            []json.RawMessage{json.RawMessage(`{"id":1}`), json.RawMessage(`{"id":2}`)},
		HasMore:          true,
		CreditsUsed:      intPtr(50),
		CreditsRemaining: intPtr(9950),
	})

	var env struct {
		Data []json.RawMessage `json:"data"`
		Meta map[string]any    `json:"meta"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v\nraw: %s", err, buf.String())
	}

	if len(env.Data) != 2 {
		t.Errorf("expected 2 items in data, got %d", len(env.Data))
	}

	count, ok := env.Meta["count"]
	if !ok {
		t.Fatal("expected count in meta")
	}
	if int(count.(float64)) != 2 {
		t.Errorf("expected count=2, got %v", count)
	}

	hasMore, ok := env.Meta["has_more"]
	if !ok {
		t.Fatal("expected has_more in meta")
	}
	if hasMore != true {
		t.Errorf("expected has_more=true, got %v", hasMore)
	}

	cu, ok := env.Meta["credits_used"]
	if !ok {
		t.Fatal("expected credits_used in meta")
	}
	if int(cu.(float64)) != 50 {
		t.Errorf("expected credits_used=50, got %v", cu)
	}

	cr, ok := env.Meta["credits_remaining"]
	if !ok {
		t.Fatal("expected credits_remaining in meta")
	}
	if int(cr.(float64)) != 9950 {
		t.Errorf("expected credits_remaining=9950, got %v", cr)
	}
}

func TestPrintPaginatedNoCredits(t *testing.T) {
	var buf bytes.Buffer
	PrintPaginated(&buf, io.Discard, &client.PaginatedResult{
		Items: []json.RawMessage{json.RawMessage(`{"id":1}`)},
	})

	var env struct {
		Data []json.RawMessage `json:"data"`
		Meta map[string]any    `json:"meta"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	if _, ok := env.Meta["credits_used"]; ok {
		t.Error("expected credits_used to be absent when nil")
	}
	if _, ok := env.Meta["credits_remaining"]; ok {
		t.Error("expected credits_remaining to be absent when nil")
	}
}

func TestPrintPaginatedCountEqualsActualItems(t *testing.T) {
	var buf bytes.Buffer
	PrintPaginated(&buf, io.Discard, &client.PaginatedResult{
		Items: []json.RawMessage{json.RawMessage(`{"id":1}`), json.RawMessage(`{"id":2}`), json.RawMessage(`{"id":3}`)},
	})

	var env struct {
		Meta map[string]any `json:"meta"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	count := int(env.Meta["count"].(float64))
	if count != 3 {
		t.Errorf("expected count=3 (actual items), got %d", count)
	}
}

func TestPrintBatchEnvelopeShape(t *testing.T) {
	var buf bytes.Buffer
	items := []json.RawMessage{
		json.RawMessage(`{"id":"P1"}`),
		json.RawMessage(`{"id":"P2"}`),
	}
	credits := client.CreditMeta{
		CreditsUsed:      intPtr(2),
		CreditsRemaining: intPtr(9998),
	}

	PrintBatch(&buf, items, nil, credits)

	var env struct {
		Data []json.RawMessage `json:"data"`
		Meta map[string]any    `json:"meta"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v\nraw: %s", err, buf.String())
	}

	if len(env.Data) != 2 {
		t.Errorf("expected 2 items in data, got %d", len(env.Data))
	}
	if int(env.Meta["count"].(float64)) != 2 {
		t.Errorf("expected count=2, got %v", env.Meta["count"])
	}
	if _, ok := env.Meta["has_more"]; ok {
		t.Error("batch response should not have has_more in meta")
	}
	if _, ok := env.Meta["missing"]; ok {
		t.Error("missing should be absent when all IDs found")
	}
	if int(env.Meta["credits_used"].(float64)) != 2 {
		t.Errorf("expected credits_used=2, got %v", env.Meta["credits_used"])
	}
	if int(env.Meta["credits_remaining"].(float64)) != 9998 {
		t.Errorf("expected credits_remaining=9998, got %v", env.Meta["credits_remaining"])
	}
}

func TestPrintBatchWithMissing(t *testing.T) {
	var buf bytes.Buffer
	items := []json.RawMessage{
		json.RawMessage(`{"id":"P1"}`),
	}
	missing := []string{"P999", "P888"}
	credits := client.CreditMeta{
		CreditsUsed:      intPtr(1),
		CreditsRemaining: intPtr(9999),
	}

	PrintBatch(&buf, items, missing, credits)

	var env struct {
		Data []json.RawMessage `json:"data"`
		Meta map[string]any    `json:"meta"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v\nraw: %s", err, buf.String())
	}

	if len(env.Data) != 1 {
		t.Errorf("expected 1 item in data, got %d", len(env.Data))
	}
	if int(env.Meta["count"].(float64)) != 1 {
		t.Errorf("expected count=1, got %v", env.Meta["count"])
	}

	missingVal, ok := env.Meta["missing"]
	if !ok {
		t.Fatal("expected missing in meta")
	}
	missingArr, ok := missingVal.([]any)
	if !ok {
		t.Fatalf("expected missing to be array, got %T", missingVal)
	}
	if len(missingArr) != 2 {
		t.Errorf("expected 2 missing IDs, got %d", len(missingArr))
	}
	if missingArr[0].(string) != "P999" || missingArr[1].(string) != "P888" {
		t.Errorf("expected missing [P999, P888], got %v", missingArr)
	}
}

func TestPrintBatchEmptyMissingSliceOmitted(t *testing.T) {
	var buf bytes.Buffer
	PrintBatch(&buf, []json.RawMessage{json.RawMessage(`{"id":"P1"}`)}, []string{}, client.CreditMeta{})

	var env struct {
		Meta map[string]any `json:"meta"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	if _, ok := env.Meta["missing"]; ok {
		t.Error("missing should be absent when empty slice provided")
	}
}

func TestPrintSingleEnvelopeShape(t *testing.T) {
	var buf bytes.Buffer
	data := map[string]any{
		"credits_used":  5432,
		"credit_limit":  10000,
		"is_over_limit": false,
	}
	credits := client.CreditMeta{
		CreditsUsed:      intPtr(0),
		CreditsRemaining: intPtr(10000),
	}

	PrintSingle(&buf, data, credits)

	var env struct {
		Data map[string]any `json:"data"`
		Meta map[string]any `json:"meta"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v\nraw: %s", err, buf.String())
	}

	// Data should be the original object.
	if env.Data["credits_used"] == nil {
		t.Error("expected credits_used in data")
	}

	// Meta should have credits but NO count or has_more.
	if _, ok := env.Meta["count"]; ok {
		t.Error("non-paginated response should not have count in meta")
	}
	if _, ok := env.Meta["has_more"]; ok {
		t.Error("non-paginated response should not have has_more in meta")
	}
	if _, ok := env.Meta["credits_used"]; !ok {
		t.Error("expected credits_used in meta")
	}
}

// errWriter rejects every write with err.
type errWriter struct{ err error }

// Write reports that nothing was written.
func (w errWriter) Write([]byte) (int, error) { return 0, w.err }

// TestPrintSingleReturnsTheWriteError verifies a failed write reaches the
// caller rather than being dropped.
func TestPrintSingleReturnsTheWriteError(t *testing.T) {
	writeErr := errors.New("no space left on device")

	err := PrintSingle(errWriter{err: writeErr}, map[string]string{"key": "value"}, client.CreditMeta{})

	if !errors.Is(err, writeErr) {
		t.Errorf("expected %v, got %v", writeErr, err)
	}
}

func TestPrintSingleNoCredits(t *testing.T) {
	var buf bytes.Buffer
	PrintSingle(&buf, map[string]string{"key": "value"}, client.CreditMeta{})

	var env struct {
		Meta map[string]any `json:"meta"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	// Meta should be empty but not nil.
	if len(env.Meta) != 0 {
		t.Errorf("expected empty meta for no-credit single response, got %v", env.Meta)
	}
}

func TestPrintPaginatedWithTotalCount(t *testing.T) {
	var buf bytes.Buffer
	PrintPaginated(&buf, io.Discard, &client.PaginatedResult{
		Items:            []json.RawMessage{json.RawMessage(`{"id":1}`)},
		HasMore:          true,
		CreditsUsed:      intPtr(1),
		CreditsRemaining: intPtr(9999),
		TotalCount:       &client.TotalCount{Value: 1234, Relation: "eq"},
	})

	var env struct {
		Data []json.RawMessage `json:"data"`
		Meta map[string]any    `json:"meta"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v\nraw: %s", err, buf.String())
	}

	tcVal, ok := env.Meta["total_count"]
	if !ok {
		t.Fatal("expected total_count in meta")
	}
	tcMap, ok := tcVal.(map[string]any)
	if !ok {
		t.Fatalf("expected total_count to be object, got %T", tcVal)
	}
	if int(tcMap["value"].(float64)) != 1234 {
		t.Errorf("expected total_count.value=1234, got %v", tcMap["value"])
	}
	if tcMap["relation"] != "eq" {
		t.Errorf("expected total_count.relation=eq, got %v", tcMap["relation"])
	}
}

func TestPrintPaginatedWithTotalCountGte(t *testing.T) {
	var buf bytes.Buffer
	PrintPaginated(&buf, io.Discard, &client.PaginatedResult{
		Items:      []json.RawMessage{json.RawMessage(`{"id":1}`)},
		HasMore:    true,
		TotalCount: &client.TotalCount{Value: 10000, Relation: "gte"},
	})

	var env struct {
		Meta map[string]any `json:"meta"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	tcVal := env.Meta["total_count"].(map[string]any)
	if int(tcVal["value"].(float64)) != 10000 {
		t.Errorf("expected total_count.value=10000, got %v", tcVal["value"])
	}
	if tcVal["relation"] != "gte" {
		t.Errorf("expected total_count.relation=gte, got %v", tcVal["relation"])
	}
}

func TestPrintPaginatedNilTotalCountOmitted(t *testing.T) {
	var buf bytes.Buffer
	PrintPaginated(&buf, io.Discard, &client.PaginatedResult{
		Items: []json.RawMessage{json.RawMessage(`{"id":1}`)},
	})

	var env struct {
		Meta map[string]any `json:"meta"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	if _, ok := env.Meta["total_count"]; ok {
		t.Error("expected total_count to be absent when nil")
	}
}

func TestPrintPaginatedTrustSummariesEmitted(t *testing.T) {
	// Spaced input and a trailing-zero literal make the guarantee testable:
	// the encoder compacts RawMessage, so the emitted bytes differ from the
	// input while the JSON value -- including numeric representation -- must
	// not.
	summaries := []json.RawMessage{
		json.RawMessage(`{"rows_flagged": 1, "expected_miss_rate": 0.031, "suppressed_scopes": []}`),
		json.RawMessage(`{"rows_flagged": 4, "expected_miss_rate": 0.0440, "suppressed_scopes": null}`),
	}

	var buf bytes.Buffer
	PrintPaginated(&buf, io.Discard, &client.PaginatedResult{
		Items:          []json.RawMessage{json.RawMessage(`{"id":"a_1"}`)},
		TrustSummaries: summaries,
	})

	var env struct {
		Meta struct {
			TrustSummaries []json.RawMessage `json:"trust_summaries"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v\nraw: %s", err, buf.String())
	}

	if len(env.Meta.TrustSummaries) != len(summaries) {
		t.Fatalf("expected %d trust summaries, got %d", len(summaries), len(env.Meta.TrustSummaries))
	}
	// The summaries are relocated, never re-derived: each parses to the same
	// JSON value it was given.
	for i, want := range summaries {
		got := string(env.Meta.TrustSummaries[i])
		if !reflect.DeepEqual(decodeJSONValue(t, string(want)), decodeJSONValue(t, got)) {
			t.Errorf("trust summary %d changed:\n want %s\n got  %s", i, want, got)
		}
	}
}

func TestPrintPaginatedTrustSummariesOmittedWhenNone(t *testing.T) {
	var buf bytes.Buffer
	PrintPaginated(&buf, io.Discard, &client.PaginatedResult{
		Items: []json.RawMessage{json.RawMessage(`{"id":"a_1"}`)},
	})

	var env struct {
		Meta map[string]any `json:"meta"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	if _, ok := env.Meta["trust_summaries"]; ok {
		t.Errorf("expected trust_summaries to be omitted, got %v", env.Meta["trust_summaries"])
	}
}

// TestPrintPaginatedMarksFreeResultLimit checks that a result the free plan
// cut reports the limit and the truncation in meta.
func TestPrintPaginatedMarksFreeResultLimit(t *testing.T) {
	var stdout bytes.Buffer

	PrintPaginated(&stdout, io.Discard, &client.PaginatedResult{
		Items:       []json.RawMessage{json.RawMessage(`{"id":1}`)},
		ResultLimit: 10,
	})

	var env struct {
		Meta map[string]any `json:"meta"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v\nraw: %s", err, stdout.String())
	}
	got := [2]any{env.Meta["result_limit"], env.Meta["result_truncated"]}
	want := [2]any{float64(10), true}
	if got != want {
		t.Errorf("expected (result_limit, result_truncated)=%v, got %v", want, got)
	}
}

// TestPrintPaginatedWritesFreeResultLimitNotice checks the stderr notice that
// names the free plan's limit and the upgrade link.
func TestPrintPaginatedWritesFreeResultLimitNotice(t *testing.T) {
	var stderr bytes.Buffer

	PrintPaginated(io.Discard, &stderr, &client.PaginatedResult{ResultLimit: 10})

	want := "The free plan returns the first 10 records of a result, and more records match. " +
		"Upgrade to get every record: https://app.shovels.ai/account?tab=subscription\n"
	if stderr.String() != want {
		t.Errorf("expected notice %q, got %q", want, stderr.String())
	}
}

// TestPrintPaginatedOmitsFreeResultLimitWhenUncut checks that a result the
// free plan did not cut adds no meta keys and no notice.
func TestPrintPaginatedOmitsFreeResultLimitWhenUncut(t *testing.T) {
	var stdout, stderr bytes.Buffer

	PrintPaginated(&stdout, &stderr, &client.PaginatedResult{
		Items: []json.RawMessage{json.RawMessage(`{"id":1}`)},
	})

	got := []any{strings.Contains(stdout.String(), "result_"), stderr.String()}
	want := []any{false, ""}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("expected (result keys in meta, notice)=%v, got %v", want, got)
	}
}
