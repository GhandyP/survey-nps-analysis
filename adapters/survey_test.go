package adapters

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"survey-nps-analysis/internal/domain"
)

func TestAnonymizeIdentifier(t *testing.T) {
	tests := []struct {
		name      string
		rawID     string
		salt      string
		wantEmpty bool
	}{
		{
			name:  "hashes email into opaque anon id",
			rawID: "alice@example.com",
			salt:  "batch-salt-1",
		},
		{
			name:  "hashes raw user id into opaque anon id",
			rawID: "user_98765",
			salt:  "batch-salt-1",
		},
		{
			name:      "blank identifier stays empty",
			rawID:     "   ",
			salt:      "batch-salt-1",
			wantEmpty: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AnonymizeIdentifier(tt.rawID, tt.salt)
			if tt.wantEmpty {
				if got != "" {
					t.Fatalf("AnonymizeIdentifier(%q, %q) = %q, want empty", tt.rawID, tt.salt, got)
				}
				return
			}

			if !strings.HasPrefix(got, "anon-") {
				t.Fatalf("got %q, want prefix %q", got, "anon-")
			}
			if len(got) != len("anon-")+12 {
				t.Fatalf("got len %d (%q), want %d", len(got), got, len("anon-")+12)
			}
			if strings.Contains(strings.ToLower(got), strings.ToLower(strings.TrimSpace(tt.rawID))) {
				t.Fatalf("anonymized id %q leaked raw input %q", got, tt.rawID)
			}

			// Deterministic for same input + salt.
			again := AnonymizeIdentifier(tt.rawID, tt.salt)
			if got != again {
				t.Fatalf("non-deterministic hash: %q vs %q", got, again)
			}

			// Different salt produces different hash.
			diffSalt := AnonymizeIdentifier(tt.rawID, tt.salt+"-other")
			if got == diffSalt {
				t.Fatalf("expected different hash for different salt, both were %q", got)
			}
		})
	}
}

func TestDetectLanguage(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{
			name: "blank text returns empty",
			text: "   \t\n ",
			want: "",
		},
		{
			name: "spanish text with accents",
			text: "Excelente atención y plataforma muy rápida.",
			want: "es",
		},
		{
			name: "spanish text without accents",
			text: "El servicio de soporte funciona muy bien para nuestro equipo",
			want: "es",
		},
		{
			name: "english text",
			text: "Great onboarding experience and fast customer support.",
			want: "en",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DetectLanguage(tt.text); got != tt.want {
				t.Fatalf("DetectLanguage(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}

func TestImportJSON(t *testing.T) {
	const salt = "test-salt-2026"

	tests := []struct {
		name      string
		input     string
		opts      ImportOptions
		wantErr   bool
		checkFunc func(t *testing.T, batch domain.SurveyBatch)
	}{
		{
			name: "canonical anonymous batch preserves IDs and tags missing language",
			input: `{
				"batchID": "q4-canonical",
				"responses": [
					{"anonymousID": "resp-001", "score": 10, "text": "Great support team", "language": "en"},
					{"anonymousID": "resp-002", "score": 0, "text": "El soporte fue muy lento"},
					{"anonymousID": "resp-003", "score": 7, "text": "   "}
				]
			}`,
			opts: ImportOptions{Salt: salt},
			checkFunc: func(t *testing.T, batch domain.SurveyBatch) {
				if batch.BatchID != "q4-canonical" {
					t.Fatalf("BatchID = %q, want %q", batch.BatchID, "q4-canonical")
				}
				if len(batch.Responses) != 3 {
					t.Fatalf("len(Responses) = %d, want 3", len(batch.Responses))
				}
				if batch.Responses[0].AnonymousID != "resp-001" || batch.Responses[0].Language != "en" {
					t.Fatalf("response[0] = %+v, unexpected", batch.Responses[0])
				}
				if batch.Responses[1].AnonymousID != "resp-002" || batch.Responses[1].Score != 0 || batch.Responses[1].Language != "es" {
					t.Fatalf("response[1] = %+v, want score 0 and language es", batch.Responses[1])
				}
				if batch.Responses[2].Language != "" {
					t.Fatalf("response[2] blank text language = %q, want empty", batch.Responses[2].Language)
				}
			},
		},
		{
			name: "raw PII export strips direct identifiers and hashes deterministically",
			input: `{
				"responses": [
					{
						"email": "maria.gomez@example.com",
						"name": "Maria Gomez",
						"user_id": "usr-42",
						"score": 9,
						"text": "Muy buen producto y equipo"
					},
					{
						"respondent_email": "john.doe@example.org",
						"respondent_name": "John Doe",
						"respondent_id": "rid-99",
						"nps_score": 6,
						"feedback": "Pricing is confusing"
					},
					{
						"email": "solo@example.net",
						"name": "Solo User",
						"score": 8,
						"comment": "Works as expected"
					}
				]
			}`,
			opts: ImportOptions{BatchID: "override-batch", Salt: salt},
			checkFunc: func(t *testing.T, batch domain.SurveyBatch) {
				if batch.BatchID != "override-batch" {
					t.Fatalf("BatchID = %q, want %q", batch.BatchID, "override-batch")
				}
				if len(batch.Responses) != 3 {
					t.Fatalf("len(Responses) = %d, want 3", len(batch.Responses))
				}

				wantID0 := AnonymizeIdentifier("usr-42", salt)
				wantID1 := AnonymizeIdentifier("rid-99", salt)
				wantID2 := AnonymizeIdentifier("solo@example.net", salt)

				if batch.Responses[0].AnonymousID != wantID0 {
					t.Fatalf("response[0].AnonymousID = %q, want %q", batch.Responses[0].AnonymousID, wantID0)
				}
				if batch.Responses[1].AnonymousID != wantID1 {
					t.Fatalf("response[1].AnonymousID = %q, want %q", batch.Responses[1].AnonymousID, wantID1)
				}
				if batch.Responses[2].AnonymousID != wantID2 {
					t.Fatalf("response[2].AnonymousID = %q, want %q", batch.Responses[2].AnonymousID, wantID2)
				}

				rawOut, err := json.Marshal(batch)
				if err != nil {
					t.Fatalf("marshal batch: %v", err)
				}
				serialized := strings.ToLower(string(rawOut))
				for _, pii := range []string{"maria.gomez", "maria gomez", "john.doe", "john doe", "solo@example.net", "usr-42", "rid-99"} {
					if strings.Contains(serialized, pii) {
						t.Fatalf("serialized batch leaked PII %q: %s", pii, serialized)
					}
				}
			},
		},
		{
			name:    "invalid JSON returns error",
			input:   `{"responses": [`,
			opts:    ImportOptions{Salt: salt},
			wantErr: true,
		},
		{
			name:    "missing score returns error",
			input:   `{"responses": [{"anonymousID": "r1", "text": "missing score"}]}`,
			opts:    ImportOptions{Salt: salt},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			batch, err := ImportJSON(strings.NewReader(tt.input), tt.opts)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (batch=%+v)", batch)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.checkFunc != nil {
				tt.checkFunc(t, batch)
			}
		})
	}
}

func TestImportCSV(t *testing.T) {
	const salt = "csv-salt-2026"

	tests := []struct {
		name      string
		csvData   string
		opts      ImportOptions
		wantErr   bool
		checkFunc func(t *testing.T, batch domain.SurveyBatch)
	}{
		{
			name: "header variants, PII stripping, and language tagging",
			csvData: strings.Join([]string{
				"  Respondent_Name , Email , Phone , User_ID , NPS_Score , Feedback , Language ",
				"Alice Smith,alice@example.com,555-123-4567,u-100,10,Fast onboarding and helpful docs,",
				"Carlos Ruiz,carlos@example.com,+54 11 4567-8901,,5,El precio es caro y lento,",
				"Jane Roe,jane@example.com,555-999-8888,u-200,8,   ,en",
			}, "\n"),
			opts: ImportOptions{BatchID: "csv-batch-1", Salt: salt},
			checkFunc: func(t *testing.T, batch domain.SurveyBatch) {
				if batch.BatchID != "csv-batch-1" {
					t.Fatalf("BatchID = %q, want %q", batch.BatchID, "csv-batch-1")
				}
				if len(batch.Responses) != 3 {
					t.Fatalf("len(Responses) = %d, want 3", len(batch.Responses))
				}

				if batch.Responses[0].AnonymousID != AnonymizeIdentifier("u-100", salt) {
					t.Fatalf("row 0 AnonymousID = %q, want hashed u-100", batch.Responses[0].AnonymousID)
				}
				if batch.Responses[0].Language != "en" || batch.Responses[0].Score != 10 {
					t.Fatalf("row 0 = %+v, unexpected", batch.Responses[0])
				}

				if batch.Responses[1].AnonymousID != AnonymizeIdentifier("carlos@example.com", salt) {
					t.Fatalf("row 1 AnonymousID = %q, want hashed email", batch.Responses[1].AnonymousID)
				}
				if batch.Responses[1].Language != "es" || batch.Responses[1].Score != 5 {
					t.Fatalf("row 1 = %+v, unexpected", batch.Responses[1])
				}

				if batch.Responses[2].Language != "en" || batch.Responses[2].Score != 8 {
					t.Fatalf("row 2 = %+v, unexpected", batch.Responses[2])
				}

				rawOut, err := json.Marshal(batch)
				if err != nil {
					t.Fatalf("marshal batch: %v", err)
				}
				serialized := strings.ToLower(string(rawOut))
				for _, pii := range []string{"alice", "carlos", "jane", "555-123-4567", "4567-8901", "u-100", "u-200"} {
					if strings.Contains(serialized, pii) {
						t.Fatalf("serialized CSV batch leaked PII %q: %s", pii, serialized)
					}
				}
			},
		},
		{
			name: "preserves existing anonymous_id column",
			csvData: strings.Join([]string{
				"anonymous_id,score,comment",
				"anon-existing-1,9,Love the product",
			}, "\n"),
			opts: ImportOptions{BatchID: "csv-anon", Salt: salt},
			checkFunc: func(t *testing.T, batch domain.SurveyBatch) {
				if len(batch.Responses) != 1 {
					t.Fatalf("len(Responses) = %d, want 1", len(batch.Responses))
				}
				if batch.Responses[0].AnonymousID != "anon-existing-1" {
					t.Fatalf("AnonymousID = %q, want %q", batch.Responses[0].AnonymousID, "anon-existing-1")
				}
			},
		},
		{
			name: "missing score column returns error",
			csvData: strings.Join([]string{
				"anonymous_id,text",
				"anon-1,No score column here",
			}, "\n"),
			opts:    ImportOptions{Salt: salt},
			wantErr: true,
		},
		{
			name: "non-integer score returns error",
			csvData: strings.Join([]string{
				"anonymous_id,score,text",
				"anon-1,8.5,Decimal score should fail",
			}, "\n"),
			opts:    ImportOptions{Salt: salt},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			batch, err := ImportCSV(strings.NewReader(tt.csvData), tt.opts)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (batch=%+v)", batch)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.checkFunc != nil {
				tt.checkFunc(t, batch)
			}
		})
	}
}

func validSampleAnalysis() domain.SurveyAnalysis {
	return domain.SurveyAnalysis{
		BatchID: "batch-2026-q4",
		NPS: domain.NPSResult{
			Score:        40,
			ScoreFloat:   40.0,
			PromoterPct:  60.0,
			PassivePct:   20.0,
			DetractorPct: 20.0,
			Suppressed:   false,
		},
		Themes: []domain.Theme{
			{
				Name:         "Customer Support",
				Summary:      "Respondents praised fast resolution times.",
				Sentiment:    "positive",
				MentionCount: 6,
				AnonymousIDs: []string{"anon-1", "anon-2", "anon-3", "anon-4", "anon-5", "anon-6"},
				Suppressed:   false,
			},
			{
				Name:              "Billing Edge Case",
				Summary:           "Suppressed due to small sample size.",
				Sentiment:         "negative",
				MentionCount:      0,
				AnonymousIDs:      nil,
				Suppressed:        true,
				SuppressionReason: "below minGroupSize (5)",
			},
		},
		SentimentSummary: domain.SentimentSummary{
			Overall:          "positive",
			Summary:          "Overall positive sentiment led by support responsiveness.",
			PositiveMentions: 6,
			NeutralMentions:  2,
			NegativeMentions: 2,
		},
		Evidence: []domain.Evidence{
			{
				AnonymousID: "anon-1",
				Quote:       "Support resolved my ticket in minutes.",
				Theme:       "Customer Support",
				Sentiment:   "positive",
				Language:    "en",
			},
		},
		Counts: domain.AnalysisCounts{
			TotalReceived:         12,
			ValidResponses:        10,
			InvalidResponses:      1,
			DuplicatesSkipped:     1,
			Promoters:             6,
			Passives:              2,
			Detractors:            2,
			BlankTextResponses:    2,
			AnalyzedTextResponses: 8,
			SuppressedGroups:      1,
			PIIRedactions:         1,
		},
		RequiresHumanReview: true,
	}
}

func TestExportReport(t *testing.T) {
	fixedNow := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	validApproval := domain.ReviewApproval{
		ReviewerID:            "reviewer-privacy-01",
		ApprovedAt:            fixedNow.Add(-5 * time.Minute),
		PrivacyChecked:        true,
		InterpretationChecked: true,
		Notes:                 "Verified k-anonymity and quote grounding.",
	}

	tests := []struct {
		name     string
		mutate   func(a *domain.SurveyAnalysis, r *domain.ReviewApproval)
		wantErr  error
		anyErr   bool
	}{
		{
			name:   "succeeds with valid approval, reconciled counts, and clean privacy audit",
			mutate: func(a *domain.SurveyAnalysis, r *domain.ReviewApproval) {},
		},
		{
			name: "denies export when review approval is empty",
			mutate: func(a *domain.SurveyAnalysis, r *domain.ReviewApproval) {
				*r = domain.ReviewApproval{}
			},
			wantErr: domain.ErrReviewRequired,
		},
		{
			name: "denies export when privacy check is false",
			mutate: func(a *domain.SurveyAnalysis, r *domain.ReviewApproval) {
				r.PrivacyChecked = false
			},
			wantErr: domain.ErrReviewRequired,
		},
		{
			name: "denies export when interpretation check is false",
			mutate: func(a *domain.SurveyAnalysis, r *domain.ReviewApproval) {
				r.InterpretationChecked = false
			},
			wantErr: domain.ErrReviewRequired,
		},
		{
			name: "denies export on unreconciled counts",
			mutate: func(a *domain.SurveyAnalysis, r *domain.ReviewApproval) {
				a.Counts.Promoters = 99
			},
			anyErr: true,
		},
		{
			name: "denies export when evidence quote leaks unredacted email",
			mutate: func(a *domain.SurveyAnalysis, r *domain.ReviewApproval) {
				a.Evidence[0].Quote = "Please reach out to alice@example.com for details."
			},
			wantErr: domain.ErrPrivacyViolation,
		},
		{
			name: "denies export when theme summary leaks unredacted phone number",
			mutate: func(a *domain.SurveyAnalysis, r *domain.ReviewApproval) {
				a.Themes[0].Summary = "User asked to call 555-123-4567 immediately."
			},
			wantErr: domain.ErrPrivacyViolation,
		},
		{
			name: "denies export when suppressed theme still leaks anonymous IDs",
			mutate: func(a *domain.SurveyAnalysis, r *domain.ReviewApproval) {
				a.Themes[1].AnonymousIDs = []string{"anon-99"}
			},
			wantErr: domain.ErrPrivacyViolation,
		},
		{
			name: "denies export when suppressed theme still exposes mention count",
			mutate: func(a *domain.SurveyAnalysis, r *domain.ReviewApproval) {
				a.Themes[1].MentionCount = 2
			},
			wantErr: domain.ErrPrivacyViolation,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			analysis := validSampleAnalysis()
			approval := validApproval
			tt.mutate(&analysis, &approval)

			report, err := ExportReport(analysis, approval, fixedNow)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("ExportReport() err = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if tt.anyErr {
				if err == nil {
					t.Fatalf("ExportReport() expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("ExportReport() unexpected error: %v", err)
			}
			if !report.ReadOnly {
				t.Fatalf("report.ReadOnly = false, want true")
			}
			if report.BatchID != analysis.BatchID {
				t.Fatalf("report.BatchID = %q, want %q", report.BatchID, analysis.BatchID)
			}
			if !report.GeneratedAt.Equal(fixedNow) {
				t.Fatalf("report.GeneratedAt = %v, want %v", report.GeneratedAt, fixedNow)
			}
		})
	}
}

func TestMarshalReportJSONAndFormatMarkdownSummary(t *testing.T) {
	fixedNow := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	approval := domain.ReviewApproval{
		ReviewerID:            "reviewer-01",
		ApprovedAt:            fixedNow,
		PrivacyChecked:        true,
		InterpretationChecked: true,
		Notes:                 "Approved for internal dashboard.",
	}

	t.Run("normal report JSON round-trip and markdown summary", func(t *testing.T) {
		report, err := ExportReport(validSampleAnalysis(), approval, fixedNow)
		if err != nil {
			t.Fatalf("ExportReport: %v", err)
		}

		payload, err := MarshalReportJSON(report)
		if err != nil {
			t.Fatalf("MarshalReportJSON: %v", err)
		}

		var decoded DashboardReport
		if err := json.Unmarshal(payload, &decoded); err != nil {
			t.Fatalf("unmarshal report JSON: %v", err)
		}
		if !decoded.ReadOnly || decoded.BatchID != report.BatchID || decoded.Approval.ReviewerID != "reviewer-01" {
			t.Fatalf("decoded report mismatch: %+v", decoded)
		}

		md := FormatMarkdownSummary(report)
		for _, want := range []string{
			"batch-2026-q4",
			"40",
			"Customer Support",
			"[SUPPRESSED]",
			"anon-1",
			"Support resolved my ticket in minutes.",
			"reviewer-01",
			"Approved for internal dashboard.",
		} {
			if !strings.Contains(md, want) {
				t.Fatalf("markdown summary missing %q:\n%s", want, md)
			}
		}
	})

	t.Run("suppressed NPS renders [SUPPRESSED] in markdown summary", func(t *testing.T) {
		analysis := validSampleAnalysis()
		analysis.NPS.Suppressed = true
		analysis.NPS.SuppressionReason = "valid responses below minGroupSize"

		report, err := ExportReport(analysis, approval, fixedNow)
		if err != nil {
			t.Fatalf("ExportReport: %v", err)
		}

		md := FormatMarkdownSummary(report)
		if !strings.Contains(md, "NPS: [SUPPRESSED]") {
			t.Fatalf("expected suppressed NPS marker in markdown:\n%s", md)
		}
	})
}

func TestExportReport_PrivacyHardening(t *testing.T) {
	now := time.Date(2026, 12, 5, 20, 0, 0, 0, time.UTC)
	approval := domain.ReviewApproval{
		ReviewerID:            "rev-sec-01",
		ApprovedAt:            now,
		PrivacyChecked:        true,
		InterpretationChecked: true,
	}
	baseCounts := domain.AnalysisCounts{
		TotalReceived:         5,
		ValidResponses:        5,
		Promoters:             5,
		AnalyzedTextResponses: 5,
	}

	tests := []struct {
		name     string
		analysis domain.SurveyAnalysis
		wantErr  error
	}{
		{
			name: "rejects 7-digit international phone format +1-555-0199",
			analysis: domain.SurveyAnalysis{
				BatchID: "b1",
				Counts:  baseCounts,
				Evidence: []domain.Evidence{
					{AnonymousID: "r1", Quote: "Call me at +1-555-0199", Theme: "Support", Sentiment: "negative"},
				},
			},
			wantErr: domain.ErrPrivacyViolation,
		},
		{
			name: "rejects evidence referencing a suppressed theme",
			analysis: domain.SurveyAnalysis{
				BatchID: "b2",
				Counts:  baseCounts,
				Themes: []domain.Theme{
					{Name: "Mobile Export", Suppressed: true, SuppressionReason: "below threshold"},
				},
				Evidence: []domain.Evidence{
					{AnonymousID: "r1", Quote: "Export is slow", Theme: "Mobile Export", Sentiment: "negative"},
				},
			},
			wantErr: domain.ErrPrivacyViolation,
		},
		{
			name: "rejects PII in theme name",
			analysis: domain.SurveyAnalysis{
				BatchID: "b3",
				Counts:  baseCounts,
				Themes: []domain.Theme{
					{Name: "Contact alice@example.com", Summary: "Support"},
				},
			},
			wantErr: domain.ErrPrivacyViolation,
		},
		{
			name: "allows ISO date in quote without false positive",
			analysis: domain.SurveyAnalysis{
				BatchID: "b4",
				Counts:  baseCounts,
				Themes: []domain.Theme{
					{Name: "Onboarding", Summary: "Launched 2026-12-05", MentionCount: 5, AnonymousIDs: []string{"r1", "r2", "r3", "r4", "r5"}},
				},
				Evidence: []domain.Evidence{
					{AnonymousID: "r1", Quote: "Started on 2026-12-05 and loved it", Theme: "Onboarding", Sentiment: "positive"},
				},
			},
			wantErr: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ExportReport(tt.analysis, approval, now)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("ExportReport() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ExportReport() unexpected error: %v", err)
			}
		})
	}
}
