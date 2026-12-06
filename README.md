# 52 — Survey and NPS analysis

## Goal

Group supplied survey responses into themes and summarize sentiment with linked anonymous IDs, without exposing respondents or changing a reporting system.

## Architecture

- **`internal/domain/schema.go` & `schema.go`**: Typed domain contract (`SurveyBatch` -> `SurveyAnalysis`), NPS boundary classifier (`0..6` detractor, `7..8` passive, `9..10` promoter), count reconciliation invariants, `AnalysisPolicy`, `ReviewApproval`, and the `ThemeAnalyzer` port interface.
- **`analysis.go`**: Deterministic NPS calculator, exact count reconciliation, input PII scrubber (emails/phones redacted before LLM exposure), k-anonymity small-sample suppression (`MinGroupSize`), and deterministic post-LLM grounding verifier (rejects hallucinated `anonymousID`s or ungrounded quotes while preserving multi-theme overlap).
- **`adk_analyzer.go`**: Read-only ADK Go (`google.golang.org/adk`) structured-output batch-session `ThemeAnalyzer` with **zero write tools** (defaults to `gemini-flash-latest`, override via `ADK_MODEL`), plus a deterministic offline `HeuristicThemeAnalyzer` for local/air-gapped execution.
- **`adapters/survey.go`**: Read-only JSON/CSV import and anonymization adapters (strips direct PII columns and hashes raw identifiers with SHA-256 + salt), lightweight EN/ES language tagging, and a review-gated report/dashboard exporter (`ExportReport` requires complete `ReviewApproval` and passes a final privacy audit).
- **`main.go`**: Read-only CLI wiring import, deterministic analysis, ADK/offline theme extraction, and review-gated JSON/Markdown export.
- **`testdata/responses.json` & `*_test.go`**: Anonymous fixtures and offline race-checked regression tests covering score boundaries, blank text, duplicate IDs, mixed language, small-sample suppression, PII redaction, grounding verification, theme overlap, and human-review export gating.

## Run

### Offline deterministic analysis (no API key required)

```bash
go run . --input testdata/responses.json --mode offline
```

### Live ADK Go + Gemini theme analysis

```bash
export GOOGLE_API_KEY="your-key"
# Optional: export ADK_MODEL="gemini-flash-latest"
go run . --input testdata/responses.json --mode adk
```

### Review-gated report export (JSON or Markdown)

Exporting a dashboard/report payload fails with `ErrReviewRequired` unless human privacy and interpretation checks are explicitly supplied:

```bash
go run . \
  --input testdata/responses.json \
  --mode offline \
  --export markdown \
  --reviewer "rev-privacy-01" \
  --privacy-checked=true \
  --interpretation-checked=true \
  --review-notes "Verified anonymity thresholds and NPS reconciliation."
```

### Run tests

```bash
go test -race -v ./...
go vet ./...
```

## Project structure

```text
52-survey-nps-analysis/
├── go.mod
├── README.md
├── main.go
├── schema.go
├── analysis.go
├── analysis_test.go
├── adk_analyzer.go
├── adk_analyzer_test.go
├── internal/domain/
│   ├── schema.go
│   └── schema_test.go
├── adapters/
│   ├── survey.go
│   └── survey_test.go
├── testdata/responses.json
├── main_test.go
└── odd/tasks/survey-nps-analysis.md
```

## Done when

- [x] Official NPS equals the tested calculation and all counts reconcile.
- [x] Themes retain anonymous IDs/evidence without exposing identity.
- [x] Fixtures cover score boundaries and small-sample policy.
- [x] Publishing analysis requires a human review of privacy and interpretation.
