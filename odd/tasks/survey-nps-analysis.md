# ODD — 52 Survey and NPS Analysis

Objective: Build a typed, deterministic, privacy-safe Survey & NPS analysis pipeline in Go with an ADK Go theme/sentiment layer, grounded anonymous evidence, and a human-reviewed export boundary.
Branch: `feat/survey-nps-analysis` (pending `git init` — repo currently has no `.git`) | Delivery strategy: `ask-on-risk` | Forecast: ~750–950 authored changed lines (will slice into <=400-line work-unit commits) | Test runner: `go test -race ./...`

## Specs

- **S1 — Standalone Go Module & Baseline Build** `[Proposed Improvement / Blocker Resolution]`
  - Scope: Initialize a buildable Go module (`go.mod`) and local git repository, and decouple the ADK runner from the unavailable external `internal/adkhelper` package (`github.com/GhandyP/adk-go-enterprise-cookbook/internal/adkhelper`).
  - Acceptance criteria: `go test ./...` and `go build ./...` succeed offline without requiring `GOOGLE_API_KEY`; live CLI execution (`go run .`) uses ADK Go (`ADK_MODEL` override, default `gemini-flash-latest`) when `GOOGLE_API_KEY` is set.
  - Checks: `go test -race ./...`, `go vet ./...`, `go build .`.

- **S2 — Typed Domain Contract & Normalization (`schema.go`)**
  - Scope: Define typed schemas matching README contract: `SurveyBatch{responses[{anonymousID, score, text}]}` -> `SurveyAnalysis{nps, themes[], sentimentSummary, evidence[], counts}`, plus explicit validation, policy config (`AnalysisPolicy`), and review metadata (`ReviewApproval`).
  - Verbatim repo contract:
    - `"Define SurveyBatch{responses[{anonymousID, score, text}]} -> SurveyAnalysis{nps, themes[], sentimentSummary, evidence[], counts}."`
    - `"Define anonymous response, NPS, theme, count, and evidence schemas."`
  - Acceptance criteria:
    - Scores validated in integer range `0..10` (`9–10` promoter, `7–8` passive, `0–6` detractor; out-of-range rejected or explicitly counted as invalid).
    - `anonymousID` must be non-empty; duplicate `anonymousID` handling is deterministic (`[Assumption]`: keep-first deduplication with `DuplicatesSkipped` count, or strict-reject mode via policy).
    - Blank `text` with a valid score is preserved for official NPS calculation and excluded from theme/quote extraction.
  - Checks: Table-driven unit tests for score boundaries (`-1, 0, 6, 7, 8, 9, 10, 11`), duplicate IDs, blank/whitespace text, empty batch, and JSON round-trip.

- **S3 — Deterministic NPS Engine & Small-Sample Privacy Suppression (`analysis.go`)**
  - Scope: Implement deterministic NPS calculation, exact count reconciliation, PII scrubbing before LLM exposure `[Proposed Improvement]`, and small-sample suppression rules.
  - Verbatim repo contract:
    - `"keep a separate deterministic NPS calculator and use no write tool in the first slice."`
    - `"Official NPS equals the tested calculation and all counts reconcile."`
    - `"Preserve anonymity, suppress small groups where policy requires, and require human review before publishing sensitive conclusions."`
  - Acceptance criteria:
    - Official NPS formula: `round(((promoters - detractors) / validResponses) * 100)` (or exact float + rounded integer; `[Assumption]`: expose both `ScoreFloat` and `Score` int).
    - Count reconciliation invariant: `Promoters + Passives + Detractors == ValidResponses` and `ValidResponses + InvalidResponses + DuplicatesSkipped == TotalReceived`.
    - Small-sample suppression (`[Assumption]`: configurable `MinGroupSize`, default `5`): cohorts or theme groups below `MinGroupSize` have counts/quotes suppressed and flagged in `SuppressedGroups` so individual respondents cannot be re-identified.
    - Input PII guardrail `[Proposed Improvement]`: scrub/reject obvious PII patterns (email addresses, phone numbers) before passing text to the LLM layer.
  - Checks: RED/GREEN unit tests for exact NPS math, boundary rounding, reconciliation invariants, small-sample suppression (`n < MinGroupSize`), and PII redaction.

- **S4 — ADK Go Theme & Sentiment Layer with Grounded Evidence (`analysis.go` / ADK adapter)**
  - Scope: Implement theme grouping and sentiment summarization via an injectable `ThemeAnalyzer` interface backed by an ADK Go v2.2.0 structured-output batch session (no write tools), plus deterministic post-LLM grounding verification `[Proposed Improvement]`.
  - Verbatim repo contract:
    - `"Add theme-analysis schema and batch session; keep a separate deterministic NPS calculator and use no write tool in the first slice."`
    - `"Themes retain anonymous IDs/evidence without exposing identity."`
    - `"Add theme/sentiment analysis with a batch session and stable IDs."`
  - Acceptance criteria:
    - `ThemeAnalyzer` interface allows offline deterministic testing with a fake/stub and live execution with ADK Go (`gemini-flash-latest` / `ADK_MODEL`).
    - ADK agent has zero write tools registered.
    - Deterministic post-processor verifies: (a) every `anonymousID` in `evidence[]` exists in the deduplicated input batch, (b) every quote is grounded in that respondent's scrubbed text, (c) overlapping themes per respondent are preserved without breaking response-count reconciliation, (d) suppressed small theme groups have quotes stripped.
    - Mixed-language responses are preserved with stable anonymous IDs and normalized theme labels (`[Assumption]`: English theme names, original-language grounded quotes).
  - Checks: Unit tests with mock/stub `ThemeAnalyzer` verifying grounding rejection of hallucinated IDs/quotes, theme overlap, mixed language, and suppression enforcement; optional live smoke test gated behind `GOOGLE_API_KEY`.

- **S5 — Survey Import, Anonymization & Human-Reviewed Report/Dashboard Adapter (`adapters/survey.go`)**
  - Scope: Implement read-only survey import/anonymization adapter (JSON/CSV -> `SurveyBatch`) and gated report/dashboard export adapter that enforces human privacy & interpretation review before publishing.
  - Verbatim repo contract:
    - `"Add survey import, anonymization, language, aggregation, and dashboard/report adapters."`
    - `"Add dashboard export only after privacy and reviewer checks pass."`
    - `"Publishing analysis requires a human review of privacy and interpretation."`
  - Acceptance criteria:
    - Import adapter strips direct identifiers (e.g., respondent email/name columns if present) and maps to opaque stable `anonymousID`s.
    - Export adapter (`ExportReport` / `ExportDashboardPayload`) returns a typed error (`ErrReviewRequired`) unless `ReviewApproval` has non-empty `ReviewerID`, `ApprovedAt`, `PrivacyChecked == true`, and `InterpretationChecked == true`, AND no unresolved privacy violations exist.
    - First slice remains strictly read-only to external reporting systems (renders/serializes payload locally; no network write tool).
  - Checks: Unit tests for import anonymization, export denial without full `ReviewApproval`, export success with valid approval, and CLI end-to-end test in `main_test.go`.

- **S6 — Comprehensive Fixtures & Regression Suite (`testdata/responses.json`, `main_test.go`)**
  - Scope: Build reusable anonymous fixture set and end-to-end validation suite covering every required edge case.
  - Verbatim repo contract:
    - `"Fixtures and validation: Cover promoter/passive/detractor scores, blank text, duplicate IDs, mixed language, small samples, and theme overlap."`
    - `"Fixtures cover score boundaries and small-sample policy."`
  - Acceptance criteria:
    - `testdata/responses.json` contains realistic anonymous fixtures covering: scores `0, 6, 7, 8, 9, 10` (plus invalid boundary case), blank/whitespace text, duplicate `anonymousID`s, mixed language (e.g., English + Spanish), small-sample theme (< `MinGroupSize`), and multi-theme overlap.
    - `main_test.go` verifies the full pipeline (import -> deterministic NPS -> theme analysis -> grounding -> suppression -> review-gated export) with `go test -race ./...`.
  - Checks: `go test -race -v ./...` passes 100% deterministically offline.

## Tasks

- [ ] **T1** (S1) | Route: `inline` (small foundational setup, ~80 lines) | Risk: item 5 (environment/module setup & dependency selection) | Bootstrap `go.mod`, `.gitignore`, local git repo on `feat/survey-nps-analysis`, and `ThemeAnalyzer` port replacing missing `internal/adkhelper` | Commit: pending
- [ ] **T2** (S2, S6) | Route: `inline` (~180 lines) | Risk: none | Define typed schemas (`schema.go`) and anonymous fixture set (`testdata/responses.json`) with RED/GREEN validation & boundary tests | Commit: pending
- [ ] **T3** (S3) | Route: `inline` (~200 lines) | Risk: item 2 (privacy/anonymity & small-sample suppression guardrails) | Implement deterministic NPS calculator, count reconciliation, PII scrubber, and small-sample suppression (`analysis.go`) with RED/GREEN tests | Commit: pending
- [ ] **T4** (S4) | Route: `inline` (~220 lines) | Risk: item 2 (privacy/grounding verification over untrusted LLM output) | Implement ADK Go batch-session `ThemeAnalyzer` adapter (read-only, no write tools) and deterministic evidence grounding/overlap/suppression post-processor with RED/GREEN tests | Commit: pending
- [ ] **T5** (S5, S6) | Route: `inline` (~200 lines) | Risk: item 2 (anonymization boundary & human-review publish gate) | Implement `adapters/survey.go` (import/anonymization + review-gated report export), wire `main.go` CLI, and complete end-to-end `main_test.go` suite | Commit: pending

## Log

- **L1 (2026-12-05 — User Request Verbatim):**
  > primero explira este repo y ve lo que tiene , luego del reconocimiento de sus elementos, estructuras y objetivos tienes que crear un odd para implementarlo de la mejor forma posible y si puedes mejorar aun mas el plan mejor

- **L2 (2026-12-05 — Repository Reconnaissance):**
  - Workspace: `/home/ghandy/Documents/52-survey-nps-analysis` (Go `go1.26.4 linux/amd64`).
  - Existing files: `README.md` (68 lines) and `main.go` (21 lines). No `.git`, no `go.mod`, no tests, no fixtures.
  - Blocker discovered: `main.go` imports `github.com/GhandyP/adk-go-enterprise-cookbook/internal/adkhelper`, which cannot be resolved in a standalone directory (Go forbids importing another module's `internal/` package).
  - Current `main.go` is a 21-line text-only prototype calling `adkhelper.Run` with free-form output.

- **L3 (2026-12-05 — Plan Improvements Added Beyond README Baseline):**
  1. **Standalone buildability & Hexagonal testability (S1, S4):** Decouple ADK Go behind a `ThemeAnalyzer` interface so deterministic math, privacy, and pipeline tests run 100% offline with `go test -race ./...` and zero API key dependency.
  2. **Defense-in-depth privacy (S3, S4):** Do not rely on LLM prompting alone for anonymity. Enforce deterministic Go-side PII scrubbing before LLM input, deterministic post-LLM grounding verification (reject hallucinated `anonymousID`s or ungrounded quotes), and deterministic k-anonymity small-sample suppression.
  3. **Exact NPS & edge-case semantics (S2, S3):** Explicitly preserve blank-text responses with valid scores in official NPS while excluding them from theme extraction; separate response-level reconciliation from multi-theme mention counts (theme overlap).
  4. **Typed HITL publish gate (S5):** Enforce `ReviewApproval` struct validation (`ErrReviewRequired`) in the export adapter rather than a soft boolean or doc-only check.

- **L4 (2026-12-05 — Open Decisions Before Implementation):**
  - **D1 (Module setup):** Confirm whether this repo should be initialized as a standalone Go module (`go.mod` + `git init`) or if it will be moved back into `adk-go-enterprise-cookbook`.
  - **D2 (Privacy & duplicate defaults):** Confirm defaults for `MinGroupSize` (proposed: `5`) and duplicate `anonymousID` policy (proposed: keep-first + count in `DuplicatesSkipped`, vs. strict batch rejection).

- **L5 (2026-12-05 — Next Step):**
  - Await user review/approval of this ODD (`odd/tasks/survey-nps-analysis.md`) and D1/D2 before starting T1.
