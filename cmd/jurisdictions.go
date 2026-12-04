package cmd

import (
	"context"
	"net/url"
	"os"

	"github.com/shovels-ai/shovels-cli/internal/client"
	"github.com/shovels-ai/shovels-cli/internal/output"
	"github.com/spf13/cobra"
)

var jurisdictionsMetricsCfg = newMetricsConfig("jurisdictions", "jurisdiction", true)

var jurisdictionsCmd = &cobra.Command{
	Use:   "jurisdictions",
	Short: "Search jurisdictions and view permit activity metrics",
	Long: `Query the Shovels jurisdiction database to resolve jurisdiction names into geo_ids,
and retrieve permit activity metrics for jurisdictions.

Available subcommands:
  search    Search jurisdictions by name to get their geo_id for use in --geo-id
  get       Get a jurisdiction's name, state, related places and ZIP codes by geo_id
  metrics   View permit activity metrics for a jurisdiction (current snapshot or monthly)
  coverage  Check which permit fields are reliably populated for a jurisdiction

Every response is a JSON envelope: {"data": [...], "meta": {...}}
get is the exception. Its data is one jurisdiction object: {"data": {...}, "meta": {}}
  shovels jurisdictions get -- "$GEO" | jq -r '.data.name'`,
	Args: groupArgs,
	RunE: printGroupHelp,
}

var jurisdictionsCoverageCmd = newCoverageCmd("jurisdiction",
	"Check which permit fields are reliably populated for a jurisdiction",
	`Check per-field data coverage for a jurisdiction before running permit queries.
Returns one item per tracked permit field that is NOT reliably populated:
tier "missing" (<10% of permits have it) or "partial" (10-80%). Fields that
are reliable (>=80%) are omitted, so an empty data array means full coverage.

GEO_ID is positional. Resolve a jurisdiction geo_id first with "jurisdictions search":
  GEO=$(shovels jurisdictions search -q "Portland" | jq -r '.data[0].geo_id')
  shovels jurisdictions coverage "$GEO" --coverage-from 2024-01-01 --coverage-to 2024-12-31

Required flags:
  --coverage-from DATE   Start date in YYYY-MM-DD format (required)
  --coverage-to DATE     End date in YYYY-MM-DD format (required)

This endpoint is credit-exempt and not paginated.

Response: {"data": [{"field": "fees", "tier": "missing", "fill_pct": 0.02, "permits_total": 12034}, ...], "meta": {}}`+coverageWhyMissing)

var jurisdictionsGetCmd = newGeoGetCmd("/jurisdictions",
	"Get a jurisdiction's name, state, related places and ZIP codes by geo_id",
	`Fetch one jurisdiction by its geo_id. Returns the jurisdiction's name and
state, the cities and counties it covers as a map of name to geo_id, and its
ZIP codes.

Note: GEO_ID is a jurisdiction geo_id and a positional argument, not a flag.
  Correct:   shovels jurisdictions get -- "$GEO"
  Incorrect: shovels jurisdictions get --geo-id "$GEO"
The "--" ends the flags, so a geo_id that starts with "-" stays an argument.

Resolve a jurisdiction geo_id first with "jurisdictions search". The "// empty" leaves GEO
empty when the search matches nothing, and get rejects an empty GEO_ID:
  GEO=$(shovels jurisdictions search -q "Portland" | jq -r '.data[0].geo_id // empty')
  shovels jurisdictions get -- "$GEO"

A geo_id of another type (city, county or address) returns a validation
error. ZIP codes and state abbreviations are not jurisdiction geo_ids. An
unknown jurisdiction geo_id returns a not-found error. Both errors exit with
code 1.

This endpoint is credit-exempt and not paginated.

Response: {"data": {"geo_id": "...", "name": "SAN FRANCISCO, CA", "state": "CA", "cities": {"NAME": "<geo_id>"}, "counties": {"NAME": "<geo_id>"}, "zipcodes": ["94102", ...]}, "meta": {}}`)

var jurisdictionsSearchCmd = &cobra.Command{
	Use:   "search",
	Short: "Search jurisdictions by name to get their geo_id for use in --geo-id",
	Long: `Search the Shovels jurisdiction database. Returns jurisdiction objects with geo_id,
name, and state fields. Use the geo_id value in --geo-id flags on permits and
contractors searches.

Required flags:
  --query, -q TEXT   Jurisdiction name to search for, e.g. "Portland" or "Miami-Dade" (required)

Examples:
  Find a jurisdiction's geo_id:
    shovels jurisdictions search --query "Portland"

  Use short flag:
    shovels jurisdictions search -q "Miami-Dade"

  Limit results:
    shovels jurisdictions search -q "Washington" --limit 5

Workflow — resolve a jurisdiction, then search permits:
  GEO=$(shovels jurisdictions search -q "Portland" | jq -r '.data[0].geo_id')
  shovels permits search --geo-id "$GEO" --permit-from 2024-01-01 --permit-to 2024-12-31

Response: {"data": [{"geo_id": "...", "name": "PORTLAND, OR", "state": "OR"}, ...], "meta": {"count": N, ...}}`,
	Annotations: map[string]string{
		AnnotationRequiresAuth: "true",
	},
	RunE: runJurisdictionsSearch,
}

func runJurisdictionsSearch(cmd *cobra.Command, args []string) error {
	if handled, err := handleSchemaFlag(cmd, commandPathFromCobra(cmd)); handled {
		return err
	}

	query, _ := cmd.Flags().GetString("query")
	if query == "" {
		output.PrintErrorTyped(os.Stderr, "required flag missing: --query (-q)", 1, client.ErrorTypeValidation)
		return &exitError{code: 1}
	}

	lc, err := parseLimitConfig(cmd)
	if err != nil {
		return err
	}

	q := url.Values{
		"q": {query},
	}

	if _, err := validateTimeout(cmd); err != nil {
		return err
	}

	if isDryRun(cmd) {
		return printDryRun(cmd, "/jurisdictions/search", q)
	}

	cl, err := newClientFromFlags(cmd)
	if err != nil {
		return err
	}

	result, err := cl.Paginate(context.Background(), "/jurisdictions/search", q, lc)
	if err != nil {
		return handleAPIError(err)
	}

	output.PrintPaginated(cmd.OutOrStdout(), cmd.ErrOrStderr(), result)
	return nil
}

var jurisdictionsMetricsCmd = &cobra.Command{
	Use:   "metrics",
	Short: "View permit activity metrics for a jurisdiction (current snapshot or monthly)",
	Long: `Retrieve permit activity metrics for a specific jurisdiction. Metrics summarize
permit counts, contractor counts, job values, approval durations, and more.

Available subcommands:
  current   Current aggregate metrics snapshot for a jurisdiction
  monthly   Monthly metrics time series for a jurisdiction over a date range

Resolve a jurisdiction geo_id first:
  GEO=$(shovels jurisdictions search -q "Portland" | jq -r '.data[0].geo_id')
  shovels jurisdictions metrics current "$GEO" --tag solar --property-type residential

` + metricsCoverageTip + `
    shovels jurisdictions coverage "$GEO" --coverage-from 2024-01-01 --coverage-to 2024-12-31`,
	Args: groupArgs,
	RunE: printGroupHelp,
}

var jurisdictionsMetricsCurrentCmd = &cobra.Command{
	Use:   "current GEO_ID",
	Short: "Current aggregate metrics snapshot for a jurisdiction",
	Long: `Retrieve current permit activity metrics for a jurisdiction. Returns aggregate
data including permit counts, contractor counts, average construction duration,
total job value, inspection pass rate, and active/in-review permit counts.

Required flags:
  --tag TEXT            Permit tag: solar, roofing, electrical, plumbing, etc. (required)
  --property-type TEXT  Property type: residential, commercial, industrial, agricultural, vacant land, exempt, miscellaneous, office, recreational (required)

Examples:
  Current solar metrics for a jurisdiction:
    GEO=$(shovels jurisdictions search -q "Portland" | jq -r '.data[0].geo_id')
    shovels jurisdictions metrics current "$GEO" --tag solar --property-type residential

Workflow — resolve jurisdiction, then query metrics:
  GEO=$(shovels jurisdictions search -q "Miami-Dade" | jq -r '.data[0].geo_id')
  shovels jurisdictions metrics current "$GEO" --tag solar --property-type residential

Response fields: geo_id, tag, property_type, permit_count, contractor_count,
avg_construction_duration, avg_approval_duration, total_job_value,
avg_inspection_pass_rate, permit_active_count, permit_in_review_count`,
	Args: exactArgsUnlessSchema(1),
	Annotations: map[string]string{
		AnnotationRequiresAuth: "true",
	},
	RunE: runMetricsCurrent(jurisdictionsMetricsCfg),
}

var jurisdictionsMetricsMonthlyCmd = &cobra.Command{
	Use:   "monthly GEO_ID",
	Short: "Monthly metrics time series for a jurisdiction over a date range",
	Long: `Retrieve monthly permit activity metrics for a jurisdiction over a specified
date range. Returns one record per month with a date field, plus permit counts,
contractor counts, average construction duration, total job value,
inspection pass rate, and active/in-review permit counts.

Required flags:
  --tag TEXT            Permit tag: solar, roofing, electrical, plumbing, etc. (required)
  --property-type TEXT  Property type: residential, commercial, industrial, agricultural, vacant land, exempt, miscellaneous, office, recreational (required)
  --metric-from DATE   Start date in YYYY-MM-DD format (required)
  --metric-to DATE     End date in YYYY-MM-DD format (required)

Examples:
  Monthly solar metrics for a jurisdiction in 2024:
    GEO=$(shovels jurisdictions search -q "Portland" | jq -r '.data[0].geo_id')
    shovels jurisdictions metrics monthly "$GEO" --tag solar --property-type residential \
      --metric-from 2024-01-01 --metric-to 2024-12-31

Workflow — resolve jurisdiction, then query monthly metrics:
  GEO=$(shovels jurisdictions search -q "Miami-Dade" | jq -r '.data[0].geo_id')
  shovels jurisdictions metrics monthly "$GEO" --tag solar --property-type residential \
    --metric-from 2024-01-01 --metric-to 2024-12-31

Response fields: date, geo_id, tag, property_type, permit_count, contractor_count,
avg_construction_duration, avg_approval_duration, total_job_value,
avg_inspection_pass_rate, permit_active_count, permit_in_review_count`,
	Args: exactArgsUnlessSchema(1),
	Annotations: map[string]string{
		AnnotationRequiresAuth: "true",
	},
	RunE: runMetricsMonthly(jurisdictionsMetricsCfg),
}

func init() {
	jurisdictionsSearchCmd.Flags().StringP("query", "q", "", "Jurisdiction name to search for, e.g. \"Portland\" or \"Miami-Dade\" (required)")
	registerSchemaFlag(jurisdictionsSearchCmd)
	registerSchemaFlag(jurisdictionsMetricsCurrentCmd)
	registerSchemaFlag(jurisdictionsMetricsMonthlyCmd)

	registerMetricsCurrentFlags(jurisdictionsMetricsCurrentCmd, true)
	registerMetricsMonthlyFlags(jurisdictionsMetricsMonthlyCmd, true)

	jurisdictionsMetricsCmd.AddCommand(jurisdictionsMetricsCurrentCmd)
	jurisdictionsMetricsCmd.AddCommand(jurisdictionsMetricsMonthlyCmd)

	jurisdictionsCmd.AddCommand(jurisdictionsSearchCmd)
	jurisdictionsCmd.AddCommand(jurisdictionsGetCmd)
	jurisdictionsCmd.AddCommand(jurisdictionsMetricsCmd)
	jurisdictionsCmd.AddCommand(jurisdictionsCoverageCmd)
	rootCmd.AddCommand(jurisdictionsCmd)
}
