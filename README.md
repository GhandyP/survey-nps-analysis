# 52 — Survey and NPS analysis

## Goal

Group supplied survey responses into themes and summarize sentiment with linked anonymous IDs, without exposing respondents or changing a reporting system.

## Run the current prototype

From this case directory:

```bash
export GOOGLE_API_KEY="your-key"
go run .
```

`internal/adkhelper.Run` uses ADK Go v2.2.0, Gemini, and `gemini-flash-latest`; set `ADK_MODEL` to override the model.

Sample prompt:

```text
Group these anonymous survey responses into themes and summarize the sentiment.
```

## What exists now

- `main.go (exists)` sends response text to one focused Gemini ADK agent.
- The result is free-form; anonymous ID, NPS score, theme, sentiment, evidence, sample size, and aggregation rules are not typed.
- This is intentionally text-only: it does not load a survey platform, calculate official NPS, or publish a dashboard.

## Missing elements

- **Contract:** Define `SurveyBatch{responses[{anonymousID, score, text}]}` -> `SurveyAnalysis{nps, themes[], sentimentSummary, evidence[], counts}`.
- **ADK layer:** Add theme-analysis schema and batch session; keep a separate deterministic NPS calculator and use no write tool in the first slice.
- **Domain boundary:** Add survey import, anonymization, language, aggregation, and dashboard/report adapters.
- **Fixtures and validation:** Cover promoter/passive/detractor scores, blank text, duplicate IDs, mixed language, small samples, and theme overlap.
- **Safety:** Preserve anonymity, suppress small groups where policy requires, and require human review before publishing sensitive conclusions.

## Target structure

```text
52-survey-nps-analysis/
├── main.go (exists)
├── README.md (exists)
├── schema.go (next)
├── analysis.go (next)
├── adapters/survey.go (next)
├── testdata/responses.json (next)
└── main_test.go (next)
```

## Implementation order

1. Define anonymous response, NPS, theme, count, and evidence schemas.
2. Implement deterministic NPS and small-sample suppression rules.
3. Add theme/sentiment analysis with a batch session and stable IDs.
4. Test score boundaries, duplicates, blank text, language, and overlap.
5. Add dashboard export only after privacy and reviewer checks pass.

## Done when

- [ ] Official NPS equals the tested calculation and all counts reconcile.
- [ ] Themes retain anonymous IDs/evidence without exposing identity.
- [ ] Fixtures cover score boundaries and small-sample policy.
- [ ] Publishing analysis requires a human review of privacy and interpretation.

## Next improvement

Implement the deterministic NPS contract and anonymous fixture set before theme generation.
