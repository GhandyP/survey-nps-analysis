package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
)

type stubThemeAnalyzer struct {
	output   ThemeAnalysisOutput
	err      error
	called   bool
	lastReq  ThemeAnalysisRequest
}

func (s *stubThemeAnalyzer) AnalyzeThemes(_ context.Context, req ThemeAnalysisRequest) (ThemeAnalysisOutput, error) {
	s.called = true
	s.lastReq = req
	if s.err != nil {
		return ThemeAnalysisOutput{}, s.err
	}
	return s.output, nil
}

func TestScrubPII(t *testing.T) {
	tests := []struct {
		name           string
		input          string
		wantText       string
		wantRedactions int
	}{
		{
			name:           "plain text without PII is unchanged",
			input:          "Onboarding was fast in 2026 and score is 10 out of 10 for resp-001.",
			wantText:       "Onboarding was fast in 2026 and score is 10 out of 10 for resp-001.",
			wantRedactions: 0,
		},
		{
			name:           "ISO date is not redacted as phone number",
			input:          "Ticket opened on 2026-12-06 and closed two days later.",
			wantText:       "Ticket opened on 2026-12-06 and closed two days later.",
			wantRedactions: 0,
		},
		{
			name:           "single email address redacted",
			input:          "Reach out at Alice.Smith+nps@sub.example.co.uk anytime.",
			wantText:       "Reach out at [REDACTED_EMAIL] anytime.",
			wantRedactions: 1,
		},
		{
			name:           "fixture email and international short phone redacted",
			input:          "El soporte tardo tres dias y los precios subieron sin aviso. Contact me at user@example.com or +1-555-0199.",
			wantText:       "El soporte tardo tres dias y los precios subieron sin aviso. Contact me at [REDACTED_EMAIL] or [REDACTED_PHONE].",
			wantRedactions: 2,
		},
		{
			name:           "multiple phone formats redacted",
			input:          "Call (555) 123-4567 or 555.987.6543 or +44 20 7946 0958.",
			wantText:       "Call [REDACTED_PHONE] or [REDACTED_PHONE] or [REDACTED_PHONE].",
			wantRedactions: 3,
		},
		{
			name:           "seven digit local phone redacted",
			input:          "My direct line is 555-0199.",
			wantText:       "My direct line is [REDACTED_PHONE].",
			wantRedactions: 1,
		},
		{
			name:           "multiple emails and phones counted accurately",
			input:          "Email a@b.com and c_d@e-f.org or call 555-123-4567.",
			wantText:       "Email [REDACTED_EMAIL] and [REDACTED_EMAIL] or call [REDACTED_PHONE].",
			wantRedactions: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotText, gotCount := ScrubPII(tt.input)
			if gotText != tt.wantText {
				t.Errorf("ScrubPII() text = %q, want %q", gotText, tt.wantText)
			}
			if gotCount != tt.wantRedactions {
				t.Errorf("ScrubPII() count = %d, want %d", gotCount, tt.wantRedactions)
			}
		})
	}
}

func TestCalculateNPS(t *testing.T) {
	defaultPolicy := DefaultAnalysisPolicy()

	tests := []struct {
		name           string
		promoters      int
		passives       int
		detractors     int
		policy         AnalysisPolicy
		wantScore      int
		wantScoreFloat float64
		wantPromPct    float64
		wantPassPct    float64
		wantDetPct     float64
		wantSuppressed bool
	}{
		{
			name:           "all promoters",
			promoters:      5,
			passives:       0,
			detractors:     0,
			policy:         defaultPolicy,
			wantScore:      100,
			wantScoreFloat: 100,
			wantPromPct:    100,
			wantPassPct:    0,
			wantDetPct:     0,
			wantSuppressed: false,
		},
		{
			name:           "all detractors",
			promoters:      0,
			passives:       0,
			detractors:     5,
			policy:         defaultPolicy,
			wantScore:      -100,
			wantScoreFloat: -100,
			wantPromPct:    0,
			wantPassPct:    0,
			wantDetPct:     100,
			wantSuppressed: false,
		},
		{
			name:           "all passives",
			promoters:      0,
			passives:       6,
			detractors:     0,
			policy:         defaultPolicy,
			wantScore:      0,
			wantScoreFloat: 0,
			wantPromPct:    0,
			wantPassPct:    100,
			wantDetPct:     0,
			wantSuppressed: false,
		},
		{
			name:           "fixture distribution rounds 8.333 to 8",
			promoters:      5,
			passives:       3,
			detractors:     4,
			policy:         defaultPolicy,
			wantScore:      8,
			wantScoreFloat: (1.0 / 12.0) * 100,
			wantPromPct:    (5.0 / 12.0) * 100,
			wantPassPct:    25,
			wantDetPct:     (4.0 / 12.0) * 100,
			wantSuppressed: false,
		},
		{
			name:           "negative fractional rounds away from zero",
			promoters:      1,
			passives:       3,
			detractors:     2,
			policy:         defaultPolicy,
			wantScore:      -17,
			wantScoreFloat: (-1.0 / 6.0) * 100,
			wantPromPct:    (1.0 / 6.0) * 100,
			wantPassPct:    50,
			wantDetPct:     (2.0 / 6.0) * 100,
			wantSuppressed: false,
		},
		{
			name:           "half value rounds away from zero",
			promoters:      5,
			passives:       1,
			detractors:     2,
			policy:         defaultPolicy,
			wantScore:      38,
			wantScoreFloat: 37.5,
			wantPromPct:    62.5,
			wantPassPct:    12.5,
			wantDetPct:     25,
			wantSuppressed: false,
		},
		{
			name:           "zero valid responses suppressed",
			promoters:      0,
			passives:       0,
			detractors:     0,
			policy:         defaultPolicy,
			wantSuppressed: true,
		},
		{
			name:           "below minimum group size suppressed",
			promoters:      3,
			passives:       1,
			detractors:     0,
			policy:         defaultPolicy,
			wantSuppressed: true,
		},
		{
			name:           "zero policy MinGroupSize normalizes to default 5",
			promoters:      4,
			passives:       0,
			detractors:     0,
			policy:         AnalysisPolicy{},
			wantSuppressed: true,
		},
		{
			name:           "custom smaller MinGroupSize allows group",
			promoters:      2,
			passives:       1,
			detractors:     0,
			policy:         AnalysisPolicy{MinGroupSize: 3},
			wantScore:      67,
			wantScoreFloat: (2.0 / 3.0) * 100,
			wantPromPct:    (2.0 / 3.0) * 100,
			wantPassPct:    (1.0 / 3.0) * 100,
			wantDetPct:     0,
			wantSuppressed: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CalculateNPS(tt.promoters, tt.passives, tt.detractors, tt.policy)
			if got.Suppressed != tt.wantSuppressed {
				t.Fatalf("Suppressed = %v, want %v", got.Suppressed, tt.wantSuppressed)
			}
			if tt.wantSuppressed {
				if got.SuppressionReason == "" {
					t.Errorf("expected non-empty SuppressionReason when suppressed")
				}
				if got.Score != 0 || got.ScoreFloat != 0 || got.PromoterPct != 0 || got.PassivePct != 0 || got.DetractorPct != 0 {
					t.Errorf("suppressed NPS must zero scores and percentages, got %+v", got)
				}
				return
			}
			if got.SuppressionReason != "" {
				t.Errorf("unexpected SuppressionReason = %q", got.SuppressionReason)
			}
			if got.Score != tt.wantScore {
				t.Errorf("Score = %d, want %d", got.Score, tt.wantScore)
			}
			if math.Abs(got.ScoreFloat-tt.wantScoreFloat) > 1e-9 {
				t.Errorf("ScoreFloat = %v, want %v", got.ScoreFloat, tt.wantScoreFloat)
			}
			if math.Abs(got.PromoterPct-tt.wantPromPct) > 1e-9 {
				t.Errorf("PromoterPct = %v, want %v", got.PromoterPct, tt.wantPromPct)
			}
			if math.Abs(got.PassivePct-tt.wantPassPct) > 1e-9 {
				t.Errorf("PassivePct = %v, want %v", got.PassivePct, tt.wantPassPct)
			}
			if math.Abs(got.DetractorPct-tt.wantDetPct) > 1e-9 {
				t.Errorf("DetractorPct = %v, want %v", got.DetractorPct, tt.wantDetPct)
			}
		})
	}
}

func TestVerifyAndGroundThemes(t *testing.T) {
	validByID := map[string]ThemeInputResponse{
		"resp-001": {AnonymousID: "resp-001", Category: CategoryPromoter, Text: "Onboarding was fast and support answered quickly.", Language: "en"},
		"resp-002": {AnonymousID: "resp-002", Category: CategoryPromoter, Text: "Great onboarding, pricing could be clearer.", Language: "en"},
		"resp-003": {AnonymousID: "resp-003", Category: CategoryPromoter, Text: "El onboarding fue muy claro y el soporte respondio rapido.", Language: "es"},
		"resp-004": {AnonymousID: "resp-004", Category: CategoryDetractor, Text: "Pricing increased unexpectedly and support stalled.", Language: "en"},
		"resp-005": {AnonymousID: "resp-005", Category: CategoryDetractor, Text: "Mobile app crashes on export.", Language: "en"},
	}

	raw := ThemeAnalysisOutput{
		Themes: []Theme{
			{
				Name:         "Onboarding",
				Summary:      "Fast and clear onboarding.",
				Sentiment:    "positive",
				MentionCount: 99, // untrusted LLM count should be overwritten
				AnonymousIDs: []string{"resp-003", "resp-001", "resp-002", "resp-001", "hallucinated-999"},
			},
			{
				Name:         "Support",
				Summary:      "Mixed support responsiveness.",
				Sentiment:    "mixed",
				MentionCount: 3,
				AnonymousIDs: []string{"resp-001", "resp-003", "resp-004"},
			},
			{
				Name:         "Mobile App",
				Summary:      "Export crash.",
				Sentiment:    "negative",
				MentionCount: 1,
				AnonymousIDs: []string{"resp-005"},
			},
		},
		SentimentSummary: SentimentSummary{
			Overall:          "mixed",
			Summary:          "Strong onboarding offset by support and mobile issues.",
			PositiveMentions: 50,
			NeutralMentions:  50,
			NegativeMentions: 50,
		},
		Evidence: []Evidence{
			{AnonymousID: "resp-001", Quote: "  ONBOARDING WAS FAST  ", Theme: "Onboarding", Sentiment: "positive", Language: "en"},
			{AnonymousID: "resp-003", Quote: "El onboarding fue muy claro", Theme: "Onboarding", Sentiment: "positive", Language: "es"},
			{AnonymousID: "resp-004", Quote: "support stalled", Theme: "Support", Sentiment: "negative", Language: "en"},
			{AnonymousID: "resp-005", Quote: "Mobile app crashes on export", Theme: "Mobile App", Sentiment: "negative", Language: "en"},
			{AnonymousID: "ghost-id", Quote: "Made up quote", Theme: "Onboarding", Sentiment: "positive", Language: "en"},
			{AnonymousID: "resp-002", Quote: "This quote is not in resp-002 text", Theme: "Onboarding", Sentiment: "neutral", Language: "en"},
			{AnonymousID: "resp-002", Quote: "   ", Theme: "Onboarding", Sentiment: "neutral", Language: "en"},
		},
	}

	policy := AnalysisPolicy{MinGroupSize: 3}
	themes, evidence, sentiment, suppressedGroups, droppedEvidence, warnings := VerifyAndGroundThemes(raw, validByID, policy)

	if suppressedGroups != 1 {
		t.Errorf("suppressedGroups = %d, want 1", suppressedGroups)
	}
	if droppedEvidence != 3 {
		t.Errorf("droppedEvidence = %d, want 3", droppedEvidence)
	}
	if len(warnings) == 0 {
		t.Errorf("expected warnings for dropped evidence and suppressed theme")
	}

	if len(themes) != 3 {
		t.Fatalf("len(themes) = %d, want 3", len(themes))
	}

	// Onboarding: 3 valid unique sorted IDs, not suppressed
	onboarding := themes[0]
	if onboarding.Suppressed {
		t.Errorf("Onboarding should not be suppressed")
	}
	if onboarding.MentionCount != 3 {
		t.Errorf("Onboarding.MentionCount = %d, want 3", onboarding.MentionCount)
	}
	wantOnboardingIDs := []string{"resp-001", "resp-002", "resp-003"}
	if !reflect.DeepEqual(onboarding.AnonymousIDs, wantOnboardingIDs) {
		t.Errorf("Onboarding.AnonymousIDs = %v, want %v", onboarding.AnonymousIDs, wantOnboardingIDs)
	}

	// Support: overlaps with Onboarding (resp-001, resp-003), not suppressed
	support := themes[1]
	if support.Suppressed || support.MentionCount != 3 {
		t.Errorf("Support = %+v, want unsuppressed MentionCount=3", support)
	}

	// Mobile App: 1 < MinGroupSize(3), suppressed
	mobile := themes[2]
	if !mobile.Suppressed {
		t.Errorf("Mobile App should be suppressed")
	}
	if mobile.MentionCount != 0 {
		t.Errorf("Mobile App MentionCount = %d, want 0", mobile.MentionCount)
	}
	if len(mobile.AnonymousIDs) != 0 {
		t.Errorf("Mobile App AnonymousIDs = %v, want empty", mobile.AnonymousIDs)
	}
	if mobile.SuppressionReason == "" {
		t.Errorf("Mobile App SuppressionReason should be non-empty")
	}

	// Surviving evidence: 3 grounded items (Mobile App evidence stripped, 3 ungrounded/unknown dropped)
	if len(evidence) != 3 {
		t.Fatalf("len(evidence) = %d, want 3; got %+v", len(evidence), evidence)
	}
	for _, ev := range evidence {
		if strings.EqualFold(ev.Theme, "Mobile App") {
			t.Errorf("evidence for suppressed theme Mobile App must be stripped: %+v", ev)
		}
	}

	// Recomputed sentiment summary from surviving evidence (2 positive, 0 neutral, 1 negative)
	if sentiment.Overall != "mixed" || sentiment.Summary != raw.SentimentSummary.Summary {
		t.Errorf("SentimentSummary metadata not preserved: %+v", sentiment)
	}
	if sentiment.PositiveMentions != 2 || sentiment.NeutralMentions != 0 || sentiment.NegativeMentions != 1 {
		t.Errorf("SentimentSummary counts = (%d, %d, %d), want (2, 0, 1)",
			sentiment.PositiveMentions, sentiment.NeutralMentions, sentiment.NegativeMentions)
	}
}

func TestAnalyzeBatch_FixtureEndToEnd(t *testing.T) {
	data, err := os.ReadFile("testdata/responses.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var batch SurveyBatch
	if err := json.Unmarshal(data, &batch); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}

	stub := &stubThemeAnalyzer{
		output: ThemeAnalysisOutput{
			Themes: []Theme{
				{
					Name:         "Onboarding",
					Summary:      "Fast and clear onboarding across English and Spanish users.",
					Sentiment:    "positive",
					AnonymousIDs: []string{"resp-001", "resp-002", "resp-003", "resp-004", "resp-005"},
				},
				{
					Name:         "Pricing",
					Summary:      "Pricing tiers and unexpected increases draw detractor feedback.",
					Sentiment:    "negative",
					AnonymousIDs: []string{"resp-002", "resp-006", "resp-008", "resp-009", "resp-010", "resp-011"},
				},
				{
					Name:         "Support",
					Summary:      "Mixed responsiveness across cohorts.",
					Sentiment:    "mixed",
					AnonymousIDs: []string{"resp-001", "resp-003", "resp-008", "resp-009", "resp-010"},
				},
				{
					Name:         "Mobile App",
					Summary:      "Export performance and crashes.",
					Sentiment:    "negative",
					AnonymousIDs: []string{"resp-011", "resp-012"},
				},
			},
			SentimentSummary: SentimentSummary{
				Overall: "mixed",
				Summary: "Strong onboarding balanced by pricing and support friction.",
			},
			Evidence: []Evidence{
				{AnonymousID: "resp-001", Quote: "Onboarding was fast", Theme: "Onboarding", Sentiment: "positive", Language: "en"},
				{AnonymousID: "resp-003", Quote: "El onboarding fue muy claro", Theme: "Onboarding", Sentiment: "positive", Language: "es"},
				{AnonymousID: "resp-008", Quote: "pricing increased unexpectedly", Theme: "Pricing", Sentiment: "negative", Language: "en"},
				{AnonymousID: "resp-009", Quote: "El soporte tardo tres dias", Theme: "Support", Sentiment: "negative", Language: "es"},
				{AnonymousID: "resp-011", Quote: "mobile app crashes on export", Theme: "Mobile App", Sentiment: "negative", Language: "en"},
				{AnonymousID: "resp-999", Quote: "hallucinated respondent", Theme: "Pricing", Sentiment: "negative", Language: "en"},
				{AnonymousID: "resp-004", Quote: "fabricated quote not in response", Theme: "Onboarding", Sentiment: "positive", Language: "en"},
			},
		},
	}

	got, err := AnalyzeBatch(context.Background(), batch, DefaultAnalysisPolicy(), stub)
	if err != nil {
		t.Fatalf("AnalyzeBatch() unexpected error: %v", err)
	}

	if !stub.called {
		t.Fatalf("expected ThemeAnalyzer to be called")
	}

	// Verify PII was scrubbed BEFORE reaching ThemeAnalyzer and blank-text resp-007 was excluded.
	if len(stub.lastReq.Responses) != 11 {
		t.Fatalf("ThemeAnalyzer received %d responses, want 11", len(stub.lastReq.Responses))
	}
	for _, r := range stub.lastReq.Responses {
		if r.AnonymousID == "resp-007" {
			t.Errorf("blank-text resp-007 must be excluded from ThemeAnalyzer input")
		}
		if strings.Contains(r.Text, "user@example.com") || strings.Contains(r.Text, "+1-555-0199") {
			t.Errorf("raw PII leaked to ThemeAnalyzer in %s: %q", r.AnonymousID, r.Text)
		}
		if r.AnonymousID == "resp-009" {
			if !strings.Contains(r.Text, "[REDACTED_EMAIL]") || !strings.Contains(r.Text, "[REDACTED_PHONE]") {
				t.Errorf("expected redacted placeholders in resp-009, got %q", r.Text)
			}
		}
	}

	// Exact NPS check: 5 promoters, 3 passives, 4 detractors -> 1/12 * 100 = 8.333... -> 8
	if got.NPS.Suppressed {
		t.Fatalf("NPS should not be suppressed")
	}
	if got.NPS.Score != 8 {
		t.Errorf("NPS.Score = %d, want 8", got.NPS.Score)
	}
	if math.Abs(got.NPS.ScoreFloat-(1.0/12.0)*100) > 1e-9 {
		t.Errorf("NPS.ScoreFloat = %v, want %v", got.NPS.ScoreFloat, (1.0/12.0)*100)
	}

	// Exact count reconciliation
	wantCounts := AnalysisCounts{
		TotalReceived:             14,
		ValidResponses:            12,
		InvalidResponses:          1,
		DuplicatesSkipped:         1,
		Promoters:                 5,
		Passives:                  3,
		Detractors:                4,
		BlankTextResponses:        1,
		AnalyzedTextResponses:     11,
		SuppressedGroups:          1,
		PIIRedactions:             2,
		DroppedUngroundedEvidence: 2,
	}
	if got.Counts != wantCounts {
		t.Errorf("Counts = %+v, want %+v", got.Counts, wantCounts)
	}
	if err := got.Counts.Reconcile(); err != nil {
		t.Errorf("Counts.Reconcile() failed: %v", err)
	}
	if !got.RequiresHumanReview {
		t.Errorf("RequiresHumanReview = false, want true")
	}

	// Mobile App theme suppressed, 4 surviving grounded evidence items
	if len(got.Evidence) != 4 {
		t.Errorf("len(Evidence) = %d, want 4", len(got.Evidence))
	}
	if got.SentimentSummary.PositiveMentions != 2 || got.SentimentSummary.NegativeMentions != 2 {
		t.Errorf("SentimentSummary = %+v, want 2 positive and 2 negative", got.SentimentSummary)
	}
}

func TestAnalyzeBatch_EdgeCases(t *testing.T) {
	t.Run("duplicate reject policy returns ErrDuplicateID", func(t *testing.T) {
		batch := SurveyBatch{
			BatchID: "dup-reject",
			Responses: []SurveyResponse{
				{AnonymousID: "r1", Score: 10, Text: "Great"},
				{AnonymousID: "r1", Score: 9, Text: "Duplicate"},
			},
		}
		policy := DefaultAnalysisPolicy()
		policy.DuplicatePolicy = DuplicateReject

		_, err := AnalyzeBatch(context.Background(), batch, policy, nil)
		if !errors.Is(err, ErrDuplicateID) {
			t.Fatalf("err = %v, want ErrDuplicateID", err)
		}
	})

	t.Run("blank anonymousID counted as invalid", func(t *testing.T) {
		batch := SurveyBatch{
			BatchID: "blank-id",
			Responses: []SurveyResponse{
				{AnonymousID: "   ", Score: 10, Text: "No ID"},
				{AnonymousID: "r1", Score: 10, Text: "Valid 1"},
				{AnonymousID: "r2", Score: 9, Text: "Valid 2"},
				{AnonymousID: "r3", Score: 8, Text: "Valid 3"},
				{AnonymousID: "r4", Score: 7, Text: "Valid 4"},
				{AnonymousID: "r5", Score: 6, Text: "Valid 5"},
			},
		}
		got, err := AnalyzeBatch(context.Background(), batch, DefaultAnalysisPolicy(), nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Counts.InvalidResponses != 1 || got.Counts.ValidResponses != 5 {
			t.Errorf("Counts = %+v, want InvalidResponses=1 ValidResponses=5", got.Counts)
		}
		if err := got.Counts.Reconcile(); err != nil {
			t.Errorf("Reconcile failed: %v", err)
		}
	})

	t.Run("small batch suppresses NPS and skips analyzer", func(t *testing.T) {
		batch := SurveyBatch{
			BatchID: "small-batch",
			Responses: []SurveyResponse{
				{AnonymousID: "r1", Score: 10, Text: "Great"},
				{AnonymousID: "r2", Score: 9, Text: "Good"},
			},
		}
		stub := &stubThemeAnalyzer{}
		got, err := AnalyzeBatch(context.Background(), batch, DefaultAnalysisPolicy(), stub)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !got.NPS.Suppressed {
			t.Errorf("expected NPS.Suppressed = true")
		}
		if stub.called {
			t.Errorf("ThemeAnalyzer must not be called when batch NPS is suppressed")
		}
		if got.Counts.SuppressedGroups != 1 {
			t.Errorf("SuppressedGroups = %d, want 1", got.Counts.SuppressedGroups)
		}
		if len(got.Themes) != 0 || len(got.Evidence) != 0 {
			t.Errorf("expected no themes/evidence when suppressed, got themes=%d evidence=%d", len(got.Themes), len(got.Evidence))
		}
		if !got.RequiresHumanReview {
			t.Errorf("RequiresHumanReview = false, want true")
		}
	})

	t.Run("empty batch suppresses NPS and reconciles", func(t *testing.T) {
		got, err := AnalyzeBatch(context.Background(), SurveyBatch{BatchID: "empty"}, DefaultAnalysisPolicy(), nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !got.NPS.Suppressed {
			t.Errorf("expected empty batch to be suppressed")
		}
		if err := got.Counts.Reconcile(); err != nil {
			t.Errorf("Reconcile failed: %v", err)
		}
		if !got.RequiresHumanReview {
			t.Errorf("RequiresHumanReview = false, want true")
		}
	})

	t.Run("analyzer error is propagated", func(t *testing.T) {
		wantErr := errors.New("upstream model unavailable")
		stub := &stubThemeAnalyzer{err: wantErr}
		batch := SurveyBatch{
			BatchID: "err-batch",
			Responses: []SurveyResponse{
				{AnonymousID: "r1", Score: 10, Text: "One"},
				{AnonymousID: "r2", Score: 9, Text: "Two"},
				{AnonymousID: "r3", Score: 8, Text: "Three"},
				{AnonymousID: "r4", Score: 7, Text: "Four"},
				{AnonymousID: "r5", Score: 6, Text: "Five"},
			},
		}
		_, err := AnalyzeBatch(context.Background(), batch, DefaultAnalysisPolicy(), stub)
		if !errors.Is(err, wantErr) {
			t.Fatalf("err = %v, want wrapped %v", err, wantErr)
		}
	})

	t.Run("ScrubPII disabled preserves text and zero redactions", func(t *testing.T) {
		stub := &stubThemeAnalyzer{}
		policy := DefaultAnalysisPolicy()
		policy.ScrubPII = false
		batch := SurveyBatch{
			BatchID: "no-scrub",
			Responses: []SurveyResponse{
				{AnonymousID: "r1", Score: 10, Text: "Contact user@example.com"},
				{AnonymousID: "r2", Score: 9, Text: "Two"},
				{AnonymousID: "r3", Score: 8, Text: "Three"},
				{AnonymousID: "r4", Score: 7, Text: "Four"},
				{AnonymousID: "r5", Score: 6, Text: "Five"},
			},
		}
		got, err := AnalyzeBatch(context.Background(), batch, policy, stub)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Counts.PIIRedactions != 0 {
			t.Errorf("PIIRedactions = %d, want 0", got.Counts.PIIRedactions)
		}
		if len(stub.lastReq.Responses) == 0 || stub.lastReq.Responses[0].Text != "Contact user@example.com" {
			t.Errorf("expected unredacted text when ScrubPII is false, got %+v", stub.lastReq.Responses)
		}
	})
}

func TestVerifyAndGroundThemes_PrivacyHardening(t *testing.T) {
	validByID := map[string]ThemeInputResponse{
		"r1": {AnonymousID: "r1", Category: CategoryPromoter, Text: "Onboarding was fast", Language: "en"},
		"r2": {AnonymousID: "r2", Category: CategoryPromoter, Text: "Onboarding was clear", Language: "en"},
		"r3": {AnonymousID: "r3", Category: CategoryPromoter, Text: "Onboarding was smooth", Language: "en"},
		"r4": {AnonymousID: "r4", Category: CategoryDetractor, Text: "Mobile export crashed", Language: "en"},
	}
	policy := AnalysisPolicy{MinGroupSize: 3, DuplicatePolicy: DuplicateKeepFirst, ScrubPII: true}

	raw := ThemeAnalysisOutput{
		Themes: []Theme{
			{Name: "Onboarding", Summary: "Fast setup", Sentiment: "positive", AnonymousIDs: []string{"r1", "r2", "r3"}},
			{Name: "Mobile Export", Summary: "Export issues", Sentiment: "negative", AnonymousIDs: []string{"r4"}},
		},
		Evidence: []Evidence{
			{AnonymousID: "r1", Quote: "Onboarding was fast", Theme: "Onboarding", Sentiment: "positive"},
			// Attempted bypass: unlisted/renamed theme name for small-sample respondent r4.
			{AnonymousID: "r4", Quote: "Mobile export crashed", Theme: "Mobile", Sentiment: "negative"},
			// Attempted bypass: valid theme name, but r4 is not a member of Onboarding.
			{AnonymousID: "r4", Quote: "Mobile export crashed", Theme: "Onboarding", Sentiment: "negative"},
		},
	}

	themes, evidence, _, suppressed, dropped, warnings := VerifyAndGroundThemes(raw, validByID, policy)
	if suppressed != 1 {
		t.Fatalf("suppressed = %d, want 1", suppressed)
	}
	if dropped != 2 {
		t.Fatalf("dropped = %d, want 2 (unlisted theme + non-member)", dropped)
	}
	if len(evidence) != 1 || evidence[0].AnonymousID != "r1" {
		t.Fatalf("surviving evidence = %+v, want only r1", evidence)
	}

	for _, th := range themes {
		if th.Name == "Mobile Export" {
			if !th.Suppressed {
				t.Fatalf("expected Mobile Export to be suppressed")
			}
			if strings.Contains(th.SuppressionReason, "(1)") {
				t.Fatalf("SuppressionReason leaked exact respondent count: %q", th.SuppressionReason)
			}
		}
	}
	for _, w := range warnings {
		if strings.Contains(w, "(1 <") {
			t.Fatalf("warning leaked exact suppressed respondent count: %q", w)
		}
	}
}
