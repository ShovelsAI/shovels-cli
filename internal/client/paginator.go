package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// MaxCeiling is the absolute upper bound for both --limit and --max-records.
// All code paths enforce this ceiling to prevent unbounded memory growth.
const MaxCeiling = 100_000

// DefaultMaxRecords is the default cap when --limit=all is used.
const DefaultMaxRecords = 10_000

// apiPageSizeMax is the maximum page size the API accepts per request.
const apiPageSizeMax = 100

// LimitConfig holds every bound on how many records one call collects: the
// caller's --limit and --max-records, plus the endpoint's own cap.
type LimitConfig struct {
	// Limit is the requested record count, or 0 for "all".
	Limit int
	// All is true when --limit=all was specified.
	All bool
	// MaxRecords is the cap for --limit=all mode.
	MaxRecords int

	// ServerCap is the endpoint's fixed maximum record count, or 0 when no
	// cap is recorded for the command. A capped endpoint ignores size and
	// returns no cursor, so nothing the CLI sends widens the result past this
	// many records.
	ServerCap int
}

// ParseLimit validates and parses the --limit flag value. Accepts a positive
// integer (1 to MaxCeiling) or the string "all". Returns an error for zero,
// negative, non-numeric, or values exceeding the ceiling.
func ParseLimit(raw string) (LimitConfig, error) {
	raw = strings.TrimSpace(raw)
	if strings.EqualFold(raw, "all") {
		return LimitConfig{All: true, MaxRecords: DefaultMaxRecords}, nil
	}

	n, err := strconv.Atoi(raw)
	if err != nil {
		return LimitConfig{}, fmt.Errorf("invalid limit %q: must be a positive integer or \"all\"", raw)
	}
	if n <= 0 {
		return LimitConfig{}, fmt.Errorf("invalid limit %d: must be a positive integer or \"all\"", n)
	}
	if n > MaxCeiling {
		return LimitConfig{}, fmt.Errorf("limit cannot exceed %d", MaxCeiling)
	}

	return LimitConfig{Limit: n}, nil
}

// ValidateMaxRecords checks --max-records against the ceiling.
func ValidateMaxRecords(maxRecords int) error {
	if maxRecords <= 0 {
		return fmt.Errorf("max-records must be a positive integer")
	}
	if maxRecords > MaxCeiling {
		return fmt.Errorf("max-records cannot exceed %d", MaxCeiling)
	}
	return nil
}

// WithMaxRecords sets the MaxRecords cap on the config. Only meaningful when
// All is true. Values exceeding MaxCeiling are clamped silently to prevent
// unbounded memory growth regardless of how the caller obtained the value.
func (lc LimitConfig) WithMaxRecords(maxRecords int) LimitConfig {
	if maxRecords > MaxCeiling {
		maxRecords = MaxCeiling
	}
	lc.MaxRecords = maxRecords
	return lc
}

// WithServerCap declares the endpoint's fixed maximum record count. Callers
// pass the cap from the command's contract record, so the request, the result
// and the classification cannot disagree about which endpoints are capped.
func (lc LimitConfig) WithServerCap(serverCap int) LimitConfig {
	lc.ServerCap = serverCap
	return lc
}

// EffectiveLimit returns the total number of records to fetch.
func (lc LimitConfig) EffectiveLimit() int {
	if lc.All {
		return lc.MaxRecords
	}
	return lc.Limit
}

// FirstPageSize returns the size parameter for the first API request.
// This is min(effectiveLimit, apiPageSizeMax), matching the paginator's
// behavior on its first iteration.
func (lc LimitConfig) FirstPageSize() int {
	return min(lc.EffectiveLimit(), apiPageSizeMax)
}

// TotalCount holds the server-side result count returned when include_count=true.
// Value is capped at 10,000 by the API; Relation is "eq" for exact counts or
// "gte" when the actual count exceeds the cap.
type TotalCount struct {
	Value    int    `json:"value"`
	Relation string `json:"relation"`
}

// pageResponse is the expected shape of a paginated API response.
type pageResponse struct {
	Items        []json.RawMessage `json:"items"`
	NextCursor   *string           `json:"next_cursor"`
	TotalCount   *TotalCount       `json:"total_count"`
	TrustSummary json.RawMessage   `json:"trust_summary"`
}

// PaginatedResult holds the assembled output from paginating through an API
// endpoint. All items are collected in memory before returning.
//
// CreditsUsed is the sum across all pages fetched. CreditsRemaining is from
// the final response (the server's most current balance). Both are nil when
// the API returns no credit headers.
type PaginatedResult struct {
	Items            []json.RawMessage
	HasMore          bool
	CreditsUsed      *int
	CreditsRemaining *int
	TotalCount       *TotalCount

	// ServerCap is the endpoint's record cap, and is 0 when the result carries
	// no cap to report: either no cap is recorded for the command, or it was
	// classified capped and then returned a cursor, which disproves the cap
	// for that response.
	ServerCap int

	// TrustSummaries holds the raw trust_summary value of every fetched
	// page that carried a non-null one, in fetch order. Pages without one
	// contribute no entry, so an index is not a page number. The bytes are
	// carried verbatim: pagination detects presence and never reads inside
	// the value.
	TrustSummaries []json.RawMessage

	// ResultLimit is the plan's record limit when it cut the result, and is 0
	// otherwise.
	ResultLimit int
}

// creditsUsedPtr returns a pointer to total if any page reported credits,
// or nil if no page included credit headers.
func creditsUsedPtr(has bool, total int) *int {
	if !has {
		return nil
	}
	return &total
}

// isNonNullJSON reports whether raw holds a JSON value other than null. An
// absent field unmarshals to a nil RawMessage; an explicit null unmarshals
// to the literal bytes "null".
func isNonNullJSON(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

// Paginate fetches records from a paginated API endpoint, following cursors
// until the requested limit is reached or no more results exist. Returns
// the full result or an error -- partial results are never exposed.
func (c *Client) Paginate(ctx context.Context, path string, query url.Values, lc LimitConfig) (*PaginatedResult, error) {
	effective := lc.EffectiveLimit()
	if effective > MaxCeiling {
		effective = MaxCeiling
	}
	collected := make([]json.RawMessage, 0, min(effective, apiPageSizeMax))

	// Clone query values to avoid mutating the caller's map.
	q := make(url.Values, len(query)+2)
	for k, v := range query {
		q[k] = append([]string(nil), v...)
	}

	var totalCreditsUsed int
	var hasCreditsUsed bool
	var lastCreditsRemaining *int
	var totalCount *TotalCount
	var trustSummaries []json.RawMessage
	var resultLimit int
	firstPage := true

	// capped stays true only while the endpoint behaves as classified. A
	// cursor disproves the cap, and the result must then describe the
	// pagination the caller got rather than the classification it arrived
	// with.
	capped := lc.ServerCap > 0

	// finish assembles the result from the values accumulated so far, so
	// every exit path reports the same cross-page state.
	finish := func(items []json.RawMessage, hasMore bool) *PaginatedResult {
		result := &PaginatedResult{
			Items:            items,
			HasMore:          hasMore,
			CreditsUsed:      creditsUsedPtr(hasCreditsUsed, totalCreditsUsed),
			CreditsRemaining: lastCreditsRemaining,
			TotalCount:       totalCount,
			TrustSummaries:   trustSummaries,
			ResultLimit:      resultLimit,
		}
		if capped {
			result.ServerCap = lc.ServerCap
		}
		return result
	}

	for {
		remaining := effective - len(collected)
		if remaining <= 0 {
			break
		}

		// A capped endpoint ignores size, so sending it advertises a bound
		// the CLI has no way to impose.
		if !capped {
			pageSize := min(remaining, apiPageSizeMax)
			q.Set("size", strconv.Itoa(pageSize))
		}

		resp, err := c.Get(ctx, path, q)
		if err != nil {
			return nil, err
		}
		if resp.Credits.CreditsUsed != nil {
			totalCreditsUsed += *resp.Credits.CreditsUsed
			hasCreditsUsed = true
		}
		lastCreditsRemaining = resp.Credits.CreditsRemaining

		var page pageResponse
		if err := json.Unmarshal(resp.Body, &page); err != nil {
			return nil, &APIError{
				Message:   fmt.Sprintf("failed to parse paginated response: %v", err),
				ExitCode:  ExitClientError,
				ErrorType: ErrorTypeClient,
			}
		}
		// The response contract requires an items array. Treat an omitted
		// or null field as a failed page so callers cannot mistake a
		// truncated result for a complete search.
		if page.Items == nil {
			return nil, &APIError{
				Message:   "invalid paginated response: expected an items array",
				ExitCode:  ExitClientError,
				ErrorType: ErrorTypeClient,
			}
		}

		// Capture total_count from the first page only; subsequent pages
		// do not include it even when include_count was requested.
		if firstPage {
			totalCount = page.TotalCount
			firstPage = false
		}

		if isNonNullJSON(page.TrustSummary) {
			trustSummaries = append(trustSummaries, page.TrustSummary)
		}

		collected = append(collected, page.Items...)

		// No more pages available from the API. Truncate to the effective
		// limit: an endpoint can serve more records than the requested size,
		// and a capped one ignores size altogether. Only a recorded cap proves
		// the excess is the caller's own --limit rather than a continuation
		// someone could fetch, so every other endpoint reports more.
		if page.NextCursor == nil || *page.NextCursor == "" {
			truncated := len(collected) > effective
			if truncated {
				collected = collected[:effective]
			}
			hasMore := truncated && !capped
			// The plan limit cut the result only when it served the plan's
			// full limit. A smaller --limit stopped first, and raising it
			// reaches more records. A capped endpoint keeps has_more false.
			if resp.ResultLimit > 0 && !capped {
				if len(collected) >= resp.ResultLimit {
					resultLimit = resp.ResultLimit
				} else {
					hasMore = true
				}
			}
			return finish(collected, hasMore), nil
		}

		// The endpoint paginates, whatever it was classified as.
		capped = false

		// Reached the requested limit with more pages available.
		if len(collected) >= effective {
			return finish(collected[:effective], true), nil
		}

		q.Set("cursor", *page.NextCursor)
	}

	// This branch handles the case where effective was already 0 or
	// we broke out of the loop after collecting enough items.
	return finish(collected, len(collected) >= effective && effective > 0), nil
}
