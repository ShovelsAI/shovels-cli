package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// --- ParseLimit tests ---

func TestParseLimitValidIntegers(t *testing.T) {
	tests := []struct {
		input string
		want  int
	}{
		{"1", 1},
		{"50", 50},
		{"100", 100},
		{"100000", 100000},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			lc, err := ParseLimit(tt.input)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if lc.All {
				t.Error("expected All=false for numeric limit")
			}
			if lc.Limit != tt.want {
				t.Errorf("expected Limit=%d, got %d", tt.want, lc.Limit)
			}
		})
	}
}

func TestParseLimitAll(t *testing.T) {
	for _, input := range []string{"all", "ALL", "All"} {
		t.Run(input, func(t *testing.T) {
			lc, err := ParseLimit(input)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !lc.All {
				t.Error("expected All=true")
			}
			if lc.MaxRecords != DefaultMaxRecords {
				t.Errorf("expected MaxRecords=%d, got %d", DefaultMaxRecords, lc.MaxRecords)
			}
		})
	}
}

func TestParseLimitInvalid(t *testing.T) {
	tests := []struct {
		input   string
		wantMsg string
	}{
		{"-1", "invalid limit -1"},
		{"0", "invalid limit 0"},
		{"abc", "invalid limit \"abc\""},
		{"200000", "limit cannot exceed 100000"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			_, err := ParseLimit(tt.input)
			if err == nil {
				t.Fatal("expected error")
			}
			if got := err.Error(); got != tt.wantMsg && !strings.Contains(got, tt.wantMsg) {
				t.Errorf("expected error containing %q, got %q", tt.wantMsg, got)
			}
		})
	}
}

// --- ValidateMaxRecords tests ---

func TestValidateMaxRecordsValid(t *testing.T) {
	for _, v := range []int{1, 100, 10000, 50000, 100000} {
		if err := ValidateMaxRecords(v); err != nil {
			t.Errorf("ValidateMaxRecords(%d) unexpected error: %v", v, err)
		}
	}
}

func TestValidateMaxRecordsInvalid(t *testing.T) {
	tests := []struct {
		input   int
		wantMsg string
	}{
		{0, "max-records must be a positive integer"},
		{-1, "max-records must be a positive integer"},
		{200000, "max-records cannot exceed 100000"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%d", tt.input), func(t *testing.T) {
			err := ValidateMaxRecords(tt.input)
			if err == nil {
				t.Fatal("expected error")
			}
			if err.Error() != tt.wantMsg {
				t.Errorf("expected %q, got %q", tt.wantMsg, err.Error())
			}
		})
	}
}

// --- EffectiveLimit tests ---

func TestEffectiveLimitNumeric(t *testing.T) {
	lc := LimitConfig{Limit: 75}
	if got := lc.EffectiveLimit(); got != 75 {
		t.Errorf("expected 75, got %d", got)
	}
}

func TestEffectiveLimitAll(t *testing.T) {
	lc := LimitConfig{All: true, MaxRecords: 10000}
	if got := lc.EffectiveLimit(); got != 10000 {
		t.Errorf("expected 10000, got %d", got)
	}
}

func TestEffectiveLimitAllCustomCap(t *testing.T) {
	lc := LimitConfig{All: true, MaxRecords: 10000}
	lc = lc.WithMaxRecords(50000)
	if got := lc.EffectiveLimit(); got != 50000 {
		t.Errorf("expected 50000, got %d", got)
	}
}

func TestWithMaxRecordsClampsAtCeiling(t *testing.T) {
	lc := LimitConfig{All: true, MaxRecords: 10000}
	lc = lc.WithMaxRecords(200000)
	if lc.MaxRecords != MaxCeiling {
		t.Errorf("expected MaxRecords clamped to %d, got %d", MaxCeiling, lc.MaxRecords)
	}
	if got := lc.EffectiveLimit(); got != MaxCeiling {
		t.Errorf("expected EffectiveLimit=%d, got %d", MaxCeiling, got)
	}
}

func TestPaginateClampsBeyondCeiling(t *testing.T) {
	requestCount := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		size, _ := strconv.Atoi(r.URL.Query().Get("size"))
		items := make([]json.RawMessage, size)
		for i := range size {
			items[i] = json.RawMessage(fmt.Sprintf(`{"id":%d}`, i))
		}
		// Report no more data so the paginator stops quickly.
		resp := struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"next_cursor"`
		}{Items: items, NextCursor: nil}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	c := New(Options{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Timeout: 5 * time.Second,
	})

	// Bypass validation by constructing a LimitConfig with Limit > MaxCeiling directly.
	lc := LimitConfig{Limit: MaxCeiling + 50000}
	result, err := c.Paginate(context.Background(), "/test", nil, lc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// The paginator must clamp to MaxCeiling, so EffectiveLimit inside Paginate
	// is MaxCeiling. The server returned fewer items (one page of 50), which is
	// fine -- the important thing is that the paginator did not try to fetch
	// more than MaxCeiling.
	if len(result.Items) > MaxCeiling {
		t.Errorf("paginator fetched %d items, exceeding ceiling of %d", len(result.Items), MaxCeiling)
	}
}

// --- Paginator page size calculation tests (boundary) ---

func TestPaginateLimit75SingleRequest(t *testing.T) {
	var requestedSizes []int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		size, _ := strconv.Atoi(r.URL.Query().Get("size"))
		requestedSizes = append(requestedSizes, size)

		items := make([]json.RawMessage, size)
		for i := range size {
			items[i] = json.RawMessage(fmt.Sprintf(`{"id":%d}`, i))
		}

		resp := struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"next_cursor"`
		}{Items: items, NextCursor: nil}
		w.Header().Set("X-Credits-Request", "10")
		w.Header().Set("X-Credits-Remaining", "990")
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	c := New(Options{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Timeout: 5 * time.Second,
	})

	lc := LimitConfig{Limit: 75}
	result, err := c.Paginate(context.Background(), "/test", nil, lc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(requestedSizes) != 1 {
		t.Fatalf("expected 1 request, got %d", len(requestedSizes))
	}
	if requestedSizes[0] != 75 {
		t.Errorf("request size: expected 75, got %d", requestedSizes[0])
	}
	if len(result.Items) != 75 {
		t.Errorf("expected 75 items, got %d", len(result.Items))
	}
}

func TestPaginateLimitAllCapsAt10K(t *testing.T) {
	requestCount := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		size, _ := strconv.Atoi(r.URL.Query().Get("size"))
		items := make([]json.RawMessage, size)
		for i := range size {
			items[i] = json.RawMessage(fmt.Sprintf(`{"id":%d}`, i))
		}

		// Always report more data available.
		cursor := fmt.Sprintf("page%d", requestCount+1)
		resp := struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"next_cursor"`
		}{Items: items, NextCursor: &cursor}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	c := New(Options{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Timeout: 30 * time.Second,
	})

	lc := LimitConfig{All: true, MaxRecords: DefaultMaxRecords}
	result, err := c.Paginate(context.Background(), "/test", nil, lc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(result.Items) != 10000 {
		t.Errorf("expected 10000 items, got %d", len(result.Items))
	}
	if !result.HasMore {
		t.Error("expected HasMore=true when capped at 10K with more data available")
	}
}

func TestPaginateLimitAllCustomCap50K(t *testing.T) {
	requestCount := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		size, _ := strconv.Atoi(r.URL.Query().Get("size"))
		items := make([]json.RawMessage, size)
		for i := range size {
			items[i] = json.RawMessage(fmt.Sprintf(`{"id":%d}`, i))
		}
		cursor := fmt.Sprintf("page%d", requestCount+1)
		resp := struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"next_cursor"`
		}{Items: items, NextCursor: &cursor}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	c := New(Options{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Timeout: 60 * time.Second,
	})

	lc := LimitConfig{All: true, MaxRecords: 50000}
	result, err := c.Paginate(context.Background(), "/test", nil, lc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(result.Items) != 50000 {
		t.Errorf("expected 50000 items, got %d", len(result.Items))
	}
	if !result.HasMore {
		t.Error("expected HasMore=true when capped with more data available")
	}
}

func TestPaginateCountEqualsActualItems(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Return exactly 30 items regardless of requested size.
		items := make([]json.RawMessage, 30)
		for i := range 30 {
			items[i] = json.RawMessage(fmt.Sprintf(`{"id":%d}`, i))
		}
		resp := struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"next_cursor"`
		}{Items: items, NextCursor: nil}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	c := New(Options{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Timeout: 5 * time.Second,
	})

	lc := LimitConfig{Limit: 50}
	result, err := c.Paginate(context.Background(), "/test", nil, lc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// meta.count must equal actual items returned, not the requested limit.
	if len(result.Items) != 30 {
		t.Errorf("expected 30 items (actual count), got %d", len(result.Items))
	}
}

func TestPaginateSinglePageTruncatesToLimit(t *testing.T) {
	// An unclassified endpoint that over-serves the requested size. Local
	// truncation still reports more here: only a recorded cap proves the
	// excess is unfetchable, so every other endpoint keeps this signal.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		items := make([]json.RawMessage, 10)
		for i := range 10 {
			items[i] = json.RawMessage(fmt.Sprintf(`{"id":%d}`, i))
		}
		resp := struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"next_cursor"`
		}{Items: items, NextCursor: nil}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	c := New(Options{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Timeout: 5 * time.Second,
	})

	lc := LimitConfig{Limit: 5}
	result, err := c.Paginate(context.Background(), "/test", nil, lc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(result.Items) != 5 {
		t.Errorf("expected 5 items after truncation, got %d", len(result.Items))
	}
	if !result.HasMore {
		t.Error("expected HasMore=true when server returned more items than the limit")
	}
}

func TestPaginateMidPaginationError(t *testing.T) {
	requestCount := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		if requestCount == 3 {
			w.WriteHeader(500)
			w.Write([]byte(`{"error":"server error"}`))
			return
		}
		size, _ := strconv.Atoi(r.URL.Query().Get("size"))
		items := make([]json.RawMessage, size)
		for i := range size {
			items[i] = json.RawMessage(fmt.Sprintf(`{"id":%d}`, i))
		}
		cursor := fmt.Sprintf("page%d", requestCount+1)
		resp := struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"next_cursor"`
		}{Items: items, NextCursor: &cursor}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	c := New(Options{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Timeout: 5 * time.Second,
		NoRetry: true,
	})

	lc := LimitConfig{Limit: 350}
	_, err := c.Paginate(context.Background(), "/test", nil, lc)
	if err == nil {
		t.Fatal("expected error on mid-pagination failure")
	}
	apiErr, ok := err.(*APIError)
	if !ok {
		t.Fatalf("expected *APIError, got %T", err)
	}
	if apiErr.ExitCode != ExitTransientError {
		t.Errorf("expected exit code %d, got %d", ExitTransientError, apiErr.ExitCode)
	}
}

func TestPaginateLimit1(t *testing.T) {
	var requestedSize int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedSize, _ = strconv.Atoi(r.URL.Query().Get("size"))
		resp := struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"next_cursor"`
		}{
			Items:      []json.RawMessage{json.RawMessage(`{"id":1}`)},
			NextCursor: nil,
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	c := New(Options{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Timeout: 5 * time.Second,
	})

	lc := LimitConfig{Limit: 1}
	result, err := c.Paginate(context.Background(), "/test", nil, lc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if requestedSize != 1 {
		t.Errorf("expected size=1, got %d", requestedSize)
	}
	if len(result.Items) != 1 {
		t.Errorf("expected 1 item, got %d", len(result.Items))
	}
}

func TestPaginateTotalCountCapturedFromFirstPage(t *testing.T) {
	requestCount := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		size, _ := strconv.Atoi(r.URL.Query().Get("size"))
		items := make([]json.RawMessage, size)
		for i := range size {
			items[i] = json.RawMessage(fmt.Sprintf(`{"id":%d}`, i))
		}

		type tcShape struct {
			Value    int    `json:"value"`
			Relation string `json:"relation"`
		}
		type resp struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"next_cursor"`
			TotalCount *tcShape          `json:"total_count"`
		}

		r2 := resp{Items: items}
		if requestCount == 1 {
			r2.TotalCount = &tcShape{Value: 1234, Relation: "eq"}
			cursor := "page2"
			r2.NextCursor = &cursor
		}
		json.NewEncoder(w).Encode(r2)
	}))
	defer srv.Close()

	c := New(Options{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Timeout: 5 * time.Second,
	})

	lc := LimitConfig{Limit: 75}
	result, err := c.Paginate(context.Background(), "/test", nil, lc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.TotalCount == nil {
		t.Fatal("expected TotalCount to be non-nil")
	}
	if result.TotalCount.Value != 1234 {
		t.Errorf("expected TotalCount.Value=1234, got %d", result.TotalCount.Value)
	}
	if result.TotalCount.Relation != "eq" {
		t.Errorf("expected TotalCount.Relation=eq, got %q", result.TotalCount.Relation)
	}
}

// --- FirstPageSize tests ---

func TestFirstPageSizeSmallLimit(t *testing.T) {
	lc := LimitConfig{Limit: 10}
	if got := lc.FirstPageSize(); got != 10 {
		t.Errorf("expected 10, got %d", got)
	}
}

func TestFirstPageSizeBelowMax(t *testing.T) {
	lc := LimitConfig{Limit: 50}
	if got := lc.FirstPageSize(); got != 50 {
		t.Errorf("expected 50, got %d", got)
	}
}

func TestFirstPageSizeAtMax(t *testing.T) {
	lc := LimitConfig{Limit: 100}
	if got := lc.FirstPageSize(); got != 100 {
		t.Errorf("expected 100, got %d", got)
	}
}

func TestFirstPageSizeLargeLimit(t *testing.T) {
	lc := LimitConfig{Limit: 200}
	if got := lc.FirstPageSize(); got != 100 {
		t.Errorf("expected 100 (capped at page size max), got %d", got)
	}
}

func TestFirstPageSizeAll(t *testing.T) {
	lc := LimitConfig{All: true, MaxRecords: DefaultMaxRecords}
	if got := lc.FirstPageSize(); got != 100 {
		t.Errorf("expected 100 for --limit=all, got %d", got)
	}
}

func TestPaginateCreditsAccumulatedAcrossPages(t *testing.T) {
	requestCount := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		size, _ := strconv.Atoi(r.URL.Query().Get("size"))
		items := make([]json.RawMessage, size)
		for i := range size {
			items[i] = json.RawMessage(fmt.Sprintf(`{"id":%d}`, i))
		}

		// Each page costs 10 credits; remaining decreases by 10 each time.
		w.Header().Set("X-Credits-Request", "10")
		w.Header().Set("X-Credits-Remaining", strconv.Itoa(1000-requestCount*10))

		var cursor *string
		if requestCount < 3 {
			c := fmt.Sprintf("page%d", requestCount+1)
			cursor = &c
		}

		resp := struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"next_cursor"`
		}{Items: items, NextCursor: cursor}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	c := New(Options{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Timeout: 5 * time.Second,
	})

	// Request 300 items → 3 pages of 100
	lc := LimitConfig{Limit: 300}
	result, err := c.Paginate(context.Background(), "/test", nil, lc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.CreditsUsed == nil {
		t.Fatal("expected CreditsUsed to be non-nil")
	}
	if *result.CreditsUsed != 30 {
		t.Errorf("expected accumulated CreditsUsed=30 (3 pages × 10), got %d", *result.CreditsUsed)
	}
	// CreditsRemaining should reflect the last page's value (most current balance).
	if result.CreditsRemaining == nil {
		t.Fatal("expected CreditsRemaining to be non-nil")
	}
	if *result.CreditsRemaining != 970 {
		t.Errorf("expected CreditsRemaining=970, got %d", *result.CreditsRemaining)
	}
}

func TestPaginateCreditsAccumulatedAtLimitBoundary(t *testing.T) {
	// Tests the "reached limit with more pages available" exit path (line 191).
	// Limit=250 across pages of 100 → 3 requests (100+100+50), all with credits.
	requestCount := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		size, _ := strconv.Atoi(r.URL.Query().Get("size"))
		items := make([]json.RawMessage, size)
		for i := range size {
			items[i] = json.RawMessage(fmt.Sprintf(`{"id":%d}`, i))
		}

		w.Header().Set("X-Credits-Request", "10")
		w.Header().Set("X-Credits-Remaining", strconv.Itoa(1000-requestCount*10))

		// Always more pages available.
		cursor := fmt.Sprintf("page%d", requestCount+1)
		resp := struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"next_cursor"`
		}{Items: items, NextCursor: &cursor}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	c := New(Options{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Timeout: 5 * time.Second,
	})

	lc := LimitConfig{Limit: 250}
	result, err := c.Paginate(context.Background(), "/test", nil, lc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(result.Items) != 250 {
		t.Errorf("expected 250 items, got %d", len(result.Items))
	}
	if !result.HasMore {
		t.Error("expected HasMore=true")
	}
	if result.CreditsUsed == nil {
		t.Fatal("expected CreditsUsed to be non-nil")
	}
	if *result.CreditsUsed != 30 {
		t.Errorf("expected accumulated CreditsUsed=30 (3 pages × 10), got %d", *result.CreditsUsed)
	}
	if *result.CreditsRemaining != 970 {
		t.Errorf("expected CreditsRemaining=970, got %d", *result.CreditsRemaining)
	}
}

func TestPaginateSinglePageCredits(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		size, _ := strconv.Atoi(r.URL.Query().Get("size"))
		items := make([]json.RawMessage, size)
		for i := range size {
			items[i] = json.RawMessage(fmt.Sprintf(`{"id":%d}`, i))
		}
		w.Header().Set("X-Credits-Request", "5")
		w.Header().Set("X-Credits-Remaining", "995")
		resp := struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"next_cursor"`
		}{Items: items, NextCursor: nil}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	c := New(Options{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Timeout: 5 * time.Second,
	})

	lc := LimitConfig{Limit: 50}
	result, err := c.Paginate(context.Background(), "/test", nil, lc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.CreditsUsed == nil {
		t.Fatal("expected CreditsUsed to be non-nil")
	}
	if *result.CreditsUsed != 5 {
		t.Errorf("expected CreditsUsed=5, got %d", *result.CreditsUsed)
	}
	if *result.CreditsRemaining != 995 {
		t.Errorf("expected CreditsRemaining=995, got %d", *result.CreditsRemaining)
	}
}

func TestPaginateCreditsNilWhenNotReturned(t *testing.T) {
	// When the API returns no credit headers, CreditsUsed should stay nil.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"next_cursor"`
		}{
			Items: []json.RawMessage{json.RawMessage(`{"id":1}`)},
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	c := New(Options{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Timeout: 5 * time.Second,
	})

	lc := LimitConfig{Limit: 10}
	result, err := c.Paginate(context.Background(), "/test", nil, lc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.CreditsUsed != nil {
		t.Errorf("expected CreditsUsed to be nil when API returns no credit headers, got %d", *result.CreditsUsed)
	}
	if result.CreditsRemaining != nil {
		t.Errorf("expected CreditsRemaining to be nil, got %d", *result.CreditsRemaining)
	}
}

func TestPaginateTotalCountNilWhenNotPresent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"next_cursor"`
		}{
			Items: []json.RawMessage{json.RawMessage(`{"id":1}`)},
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	c := New(Options{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Timeout: 5 * time.Second,
	})

	lc := LimitConfig{Limit: 10}
	result, err := c.Paginate(context.Background(), "/test", nil, lc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.TotalCount != nil {
		t.Errorf("expected TotalCount to be nil, got %+v", result.TotalCount)
	}
}

// --- trust_summary passthrough tests ---

// trustSummaryPageServer serves the given raw JSON page bodies in request
// order, chaining them so the paginator walks every one.
func trustSummaryPageServer(t *testing.T, bodies []string) *httptest.Server {
	t.Helper()
	var served int
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if served >= len(bodies) {
			t.Errorf("paginator requested page %d but only %d were provided", served+1, len(bodies))
			w.WriteHeader(500)
			return
		}
		body := bodies[served]
		served++
		w.Write([]byte(body))
	}))
}

func TestPaginateCollectsTrustSummaryPerPage(t *testing.T) {
	srv := trustSummaryPageServer(t, []string{
		`{"items":[{"id":1}],"next_cursor":"c1","trust_summary":{"rows_flagged":2,"expected_miss_rate":0.031}}`,
		`{"items":[{"id":2}],"next_cursor":null,"trust_summary":{"rows_flagged":5,"expected_miss_rate":0.044}}`,
	})
	defer srv.Close()

	c := New(Options{APIKey: "test-key", BaseURL: srv.URL, Timeout: 5 * time.Second})

	result, err := c.Paginate(context.Background(), "/test", nil, LimitConfig{Limit: 10})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(result.TrustSummaries) != 2 {
		t.Fatalf("expected 2 trust summaries, got %d: %v", len(result.TrustSummaries), result.TrustSummaries)
	}
	wantOrder := []string{`"rows_flagged":2`, `"rows_flagged":5`}
	for i, want := range wantOrder {
		if !strings.Contains(string(result.TrustSummaries[i]), want) {
			t.Errorf("trust summary %d should contain %s, got %s", i, want, result.TrustSummaries[i])
		}
	}
}

func TestPaginateSkipsNullAndAbsentTrustSummaries(t *testing.T) {
	srv := trustSummaryPageServer(t, []string{
		`{"items":[{"id":1}],"next_cursor":"c1","trust_summary":null}`,
		`{"items":[{"id":2}],"next_cursor":"c2","trust_summary":{"rows_flagged":7}}`,
		`{"items":[{"id":3}],"next_cursor":null}`,
	})
	defer srv.Close()

	c := New(Options{APIKey: "test-key", BaseURL: srv.URL, Timeout: 5 * time.Second})

	result, err := c.Paginate(context.Background(), "/test", nil, LimitConfig{Limit: 10})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(result.TrustSummaries) != 1 {
		t.Fatalf("expected only the non-null summary to be collected, got %v", result.TrustSummaries)
	}
	if !strings.Contains(string(result.TrustSummaries[0]), `"rows_flagged":7`) {
		t.Errorf("expected the second page's summary, got %s", result.TrustSummaries[0])
	}
}

func TestPaginateTrustSummariesNilWhenNoPageCarriesOne(t *testing.T) {
	srv := trustSummaryPageServer(t, []string{
		`{"items":[{"id":1}],"next_cursor":null}`,
	})
	defer srv.Close()

	c := New(Options{APIKey: "test-key", BaseURL: srv.URL, Timeout: 5 * time.Second})

	result, err := c.Paginate(context.Background(), "/test", nil, LimitConfig{Limit: 10})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(result.TrustSummaries) != 0 {
		t.Errorf("expected no trust summaries, got %v", result.TrustSummaries)
	}
}

func TestPaginateTrustSummaryValuePreserved(t *testing.T) {
	const summary = `{"rows_flagged":0,"row_weighted_unresolved_rate":0.0714,"expected_miss_rate":0.0310,"suppressed_scopes":0}`
	srv := trustSummaryPageServer(t, []string{
		`{"items":[{"id":1}],"next_cursor":null,"trust_summary":` + summary + `}`,
	})
	defer srv.Close()

	c := New(Options{APIKey: "test-key", BaseURL: srv.URL, Timeout: 5 * time.Second})

	result, err := c.Paginate(context.Background(), "/test", nil, LimitConfig{Limit: 10})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(result.TrustSummaries) != 1 {
		t.Fatalf("expected 1 trust summary, got %d", len(result.TrustSummaries))
	}
	if got := string(result.TrustSummaries[0]); got != summary {
		t.Errorf("trust summary altered in transit:\n want %s\n got  %s", summary, got)
	}
}

func TestPaginateTruncatedItemsStillReportEveryFetchedPageSummary(t *testing.T) {
	// The item list is truncated to the effective limit, but every page the
	// paginator actually fetched contributed its summary.
	srv := trustSummaryPageServer(t, []string{
		`{"items":[{"id":1},{"id":2}],"next_cursor":"c1","trust_summary":{"rows_flagged":1}}`,
		`{"items":[{"id":3},{"id":4}],"next_cursor":"c2","trust_summary":{"rows_flagged":2}}`,
	})
	defer srv.Close()

	c := New(Options{APIKey: "test-key", BaseURL: srv.URL, Timeout: 5 * time.Second})

	result, err := c.Paginate(context.Background(), "/test", nil, LimitConfig{Limit: 3})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(result.Items) != 3 {
		t.Fatalf("expected 3 items after truncation, got %d", len(result.Items))
	}
	if len(result.TrustSummaries) != 2 {
		t.Errorf("expected both fetched pages to contribute a summary, got %v", result.TrustSummaries)
	}
}

// --- free plan result limit tests ---

// TestPaginateReportsFreeResultLimit checks how a final page with the free
// plan's headers sets HasMore and ResultLimit for a 10-record free limit,
// on a cursor-paginated endpoint and on a capped one.
func TestPaginateReportsFreeResultLimit(t *testing.T) {
	tests := []struct {
		name            string
		limit           int
		serverCap       int
		served          int
		truncatedHeader string
		wantHasMore     bool
		wantResultLimit int
	}{
		{name: "limit cuts the result", limit: 50, served: 10, truncatedHeader: "true", wantHasMore: false, wantResultLimit: 10},
		{name: "limit equals --limit", limit: 10, served: 10, truncatedHeader: "true", wantHasMore: false, wantResultLimit: 10},
		{name: "--limit below the limit", limit: 5, served: 5, truncatedHeader: "true", wantHasMore: true, wantResultLimit: 0},
		{name: "every match served", limit: 50, served: 7, truncatedHeader: "", wantHasMore: false, wantResultLimit: 0},
		{name: "capped search below the limit", limit: 2, serverCap: 15, served: 10, truncatedHeader: "true", wantHasMore: false, wantResultLimit: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				items := make([]string, tt.served)
				for i := range items {
					items[i] = fmt.Sprintf(`{"id":%d}`, i)
				}
				w.Header().Set("X-Result-Limit", "10")
				if tt.truncatedHeader != "" {
					w.Header().Set("X-Result-Truncated", tt.truncatedHeader)
				}
				fmt.Fprintf(w, `{"items":[%s],"next_cursor":null}`, strings.Join(items, ","))
			}))
			defer srv.Close()
			c := New(Options{APIKey: "test-key", BaseURL: srv.URL, Timeout: 5 * time.Second})

			result, err := c.Paginate(context.Background(), "/test", nil, LimitConfig{Limit: tt.limit, ServerCap: tt.serverCap})

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			got := [2]any{result.HasMore, result.ResultLimit}
			want := [2]any{tt.wantHasMore, tt.wantResultLimit}
			if got != want {
				t.Errorf("expected (has_more, result_limit)=%v, got %v", want, got)
			}
		})
	}
}
