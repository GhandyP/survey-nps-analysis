package domain

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestClassifyScore(t *testing.T) {
	tests := []struct {
		name    string
		score   int
		want    NPSCategory
		wantErr error
	}{
		{name: "below minimum boundary", score: -1, wantErr: ErrInvalidScore},
		{name: "minimum detractor", score: 0, want: CategoryDetractor},
		{name: "upper detractor boundary", score: 6, want: CategoryDetractor},
		{name: "lower passive boundary", score: 7, want: CategoryPassive},
		{name: "upper passive boundary", score: 8, want: CategoryPassive},
		{name: "lower promoter boundary", score: 9, want: CategoryPromoter},
		{name: "maximum promoter", score: 10, want: CategoryPromoter},
		{name: "above maximum boundary", score: 11, wantErr: ErrInvalidScore},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ClassifyScore(tt.score)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("ClassifyScore(%d) error = %v, want %v", tt.score, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ClassifyScore(%d) unexpected error: %v", tt.score, err)
			}
			if got != tt.want {
				t.Fatalf("ClassifyScore(%d) = %q, want %q", tt.score, got, tt.want)
			}
		})
	}
}

func TestAnalysisCountsReconcile(t *testing.T) {
	tests := []struct {
		name    string
		counts  AnalysisCounts
		wantErr bool
	}{
		{
			name: "valid reconciled counts",
			counts: AnalysisCounts{
				TotalReceived:         10,
				ValidResponses:        8,
				InvalidResponses:      1,
				DuplicatesSkipped:     1,
				Promoters:             4,
				Passives:              2,
				Detractors:            2,
				BlankTextResponses:    1,
				AnalyzedTextResponses: 7,
			},
			wantErr: false,
		},
		{
			name: "bucket mismatch",
			counts: AnalysisCounts{
				TotalReceived:         5,
				ValidResponses:        5,
				Promoters:             2,
				Passives:              1,
				Detractors:            1,
				AnalyzedTextResponses: 5,
			},
			wantErr: true,
		},
		{
			name: "total mismatch",
			counts: AnalysisCounts{
				TotalReceived:         6,
				ValidResponses:        4,
				InvalidResponses:      1,
				DuplicatesSkipped:     0,
				Promoters:             2,
				Passives:              1,
				Detractors:            1,
				AnalyzedTextResponses: 4,
			},
			wantErr: true,
		},
		{
			name: "text split mismatch",
			counts: AnalysisCounts{
				TotalReceived:         4,
				ValidResponses:        4,
				Promoters:             2,
				Passives:              1,
				Detractors:            1,
				BlankTextResponses:    1,
				AnalyzedTextResponses: 2,
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.counts.Reconcile()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Reconcile() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestReviewApprovalValidate(t *testing.T) {
	now := time.Date(2026, 12, 5, 19, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		approval ReviewApproval
		wantErr  error
	}{
		{
			name: "complete approval passes",
			approval: ReviewApproval{
				ReviewerID:            "rev-privacy-01",
				ApprovedAt:            now,
				PrivacyChecked:        true,
				InterpretationChecked: true,
				Notes:                 "Verified anonymity and cohort thresholds.",
			},
		},
		{
			name: "missing reviewer ID fails",
			approval: ReviewApproval{
				ApprovedAt:            now,
				PrivacyChecked:        true,
				InterpretationChecked: true,
			},
			wantErr: ErrReviewRequired,
		},
		{
			name: "missing privacy check fails",
			approval: ReviewApproval{
				ReviewerID:            "rev-01",
				ApprovedAt:            now,
				PrivacyChecked:        false,
				InterpretationChecked: true,
			},
			wantErr: ErrReviewRequired,
		},
		{
			name: "missing interpretation check fails",
			approval: ReviewApproval{
				ReviewerID:            "rev-01",
				ApprovedAt:            now,
				PrivacyChecked:        true,
				InterpretationChecked: false,
			},
			wantErr: ErrReviewRequired,
		},
		{
			name: "missing timestamp fails",
			approval: ReviewApproval{
				ReviewerID:            "rev-01",
				PrivacyChecked:        true,
				InterpretationChecked: true,
			},
			wantErr: ErrReviewRequired,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.approval.Validate()
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("Validate() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Validate() unexpected error: %v", err)
			}
		})
	}
}

func TestSurveyBatchJSONRoundTrip(t *testing.T) {
	in := SurveyBatch{
		BatchID: "q4-2026",
		Responses: []SurveyResponse{
			{AnonymousID: "anon-001", Score: 10, Text: "Fast onboarding and clear docs.", Language: "en"},
			{AnonymousID: "anon-002", Score: 6, Text: "El soporte tardo demasiado.", Language: "es"},
		},
	}

	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("Marshal() error: %v", err)
	}
	var out SurveyBatch
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("Unmarshal() error: %v", err)
	}
	if out.BatchID != in.BatchID || len(out.Responses) != len(in.Responses) {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", out, in)
	}
}
