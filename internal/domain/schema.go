package domain

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Sentinel errors for contract validation and safety gates.
var (
	ErrInvalidBatch     = errors.New("invalid survey batch")
	ErrMissingAnonymous = errors.New("missing anonymousID")
	ErrInvalidScore     = errors.New("score out of valid 0..10 range")
	ErrDuplicateID      = errors.New("duplicate anonymousID")
	ErrReviewRequired   = errors.New("human privacy and interpretation review required before publishing")
	ErrPrivacyViolation = errors.New("privacy policy violation")
)

// NPSCategory represents the official NPS classification bucket.
type NPSCategory string

const (
	CategoryPromoter  NPSCategory = "promoter"
	CategoryPassive   NPSCategory = "passive"
	CategoryDetractor NPSCategory = "detractor"
)

// DuplicatePolicy controls how duplicate anonymousIDs in a batch are handled.
type DuplicatePolicy string

const (
	DuplicateKeepFirst DuplicatePolicy = "keep_first"
	DuplicateReject    DuplicatePolicy = "reject"
)

// SurveyResponse is a single anonymous survey entry.
type SurveyResponse struct {
	AnonymousID string `json:"anonymousID"`
	Score       int    `json:"score"`
	Text        string `json:"text"`
	Language    string `json:"language,omitempty"`
}

// SurveyBatch is the input contract for survey and NPS analysis.
type SurveyBatch struct {
	BatchID   string           `json:"batchID,omitempty"`
	Responses []SurveyResponse `json:"responses"`
}

// AnalysisPolicy configures deterministic calculation and privacy guardrails.
type AnalysisPolicy struct {
	// MinGroupSize is the minimum cohort or theme size required before exposing
	// counts, quotes, or cohort-level NPS scores (k-anonymity guardrail).
	MinGroupSize int `json:"minGroupSize"`
	// DuplicatePolicy specifies whether duplicate anonymousIDs are skipped or rejected.
	DuplicatePolicy DuplicatePolicy `json:"duplicatePolicy"`
	// ScrubPII enables deterministic redaction of emails/phones before LLM analysis.
	ScrubPII bool `json:"scrubPII"`
	// TargetThemeLanguage normalizes theme names to a target language (e.g. "en").
	TargetThemeLanguage string `json:"targetThemeLanguage"`
}

// DefaultAnalysisPolicy returns safe defaults for privacy and reproducibility.
func DefaultAnalysisPolicy() AnalysisPolicy {
	return AnalysisPolicy{
		MinGroupSize:        5,
		DuplicatePolicy:     DuplicateKeepFirst,
		ScrubPII:            true,
		TargetThemeLanguage: "en",
	}
}

// Normalize fills zero-valued policy fields with safe defaults.
func (p AnalysisPolicy) Normalize() AnalysisPolicy {
	def := DefaultAnalysisPolicy()
	if p.MinGroupSize <= 0 {
		p.MinGroupSize = def.MinGroupSize
	}
	if p.DuplicatePolicy == "" {
		p.DuplicatePolicy = def.DuplicatePolicy
	}
	if p.TargetThemeLanguage == "" {
		p.TargetThemeLanguage = def.TargetThemeLanguage
	}
	return p
}

// ReviewApproval records mandatory human sign-off before exporting or publishing.
type ReviewApproval struct {
	ReviewerID            string    `json:"reviewerID"`
	ApprovedAt            time.Time `json:"approvedAt"`
	PrivacyChecked        bool      `json:"privacyChecked"`
	InterpretationChecked bool      `json:"interpretationChecked"`
	Notes                 string    `json:"notes,omitempty"`
}

// Validate enforces that all required human-review checks are complete.
func (r ReviewApproval) Validate() error {
	var missing []string
	if strings.TrimSpace(r.ReviewerID) == "" {
		missing = append(missing, "reviewerID")
	}
	if r.ApprovedAt.IsZero() {
		missing = append(missing, "approvedAt")
	}
	if !r.PrivacyChecked {
		missing = append(missing, "privacyChecked")
	}
	if !r.InterpretationChecked {
		missing = append(missing, "interpretationChecked")
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: missing %s", ErrReviewRequired, strings.Join(missing, ", "))
	}
	return nil
}

// NPSResult holds deterministic NPS calculations and suppression status.
type NPSResult struct {
	Score             int     `json:"score"`
	ScoreFloat        float64 `json:"scoreFloat"`
	PromoterPct       float64 `json:"promoterPct"`
	PassivePct        float64 `json:"passivePct"`
	DetractorPct      float64 `json:"detractorPct"`
	Suppressed        bool    `json:"suppressed"`
	SuppressionReason string  `json:"suppressionReason,omitempty"`
}

// Evidence links a grounded representative quote to a supplied anonymousID.
type Evidence struct {
	AnonymousID string `json:"anonymousID"`
	Quote       string `json:"quote"`
	Theme       string `json:"theme"`
	Sentiment   string `json:"sentiment"`
	Language    string `json:"language,omitempty"`
}

// Theme represents a grouped survey topic with privacy-safe attribution.
type Theme struct {
	Name              string   `json:"name"`
	Summary           string   `json:"summary"`
	Sentiment         string   `json:"sentiment"`
	MentionCount      int      `json:"mentionCount"`
	AnonymousIDs      []string `json:"anonymousIDs,omitempty"`
	Suppressed        bool     `json:"suppressed"`
	SuppressionReason string   `json:"suppressionReason,omitempty"`
}

// SentimentSummary aggregates qualitative sentiment across analyzed responses.
type SentimentSummary struct {
	Overall          string `json:"overall"`
	Summary          string `json:"summary"`
	PositiveMentions int    `json:"positiveMentions"`
	NeutralMentions  int    `json:"neutralMentions"`
	NegativeMentions int    `json:"negativeMentions"`
}

// AnalysisCounts reconciles every response and privacy guardrail action.
type AnalysisCounts struct {
	TotalReceived             int `json:"totalReceived"`
	ValidResponses            int `json:"validResponses"`
	InvalidResponses          int `json:"invalidResponses"`
	DuplicatesSkipped         int `json:"duplicatesSkipped"`
	Promoters                 int `json:"promoters"`
	Passives                  int `json:"passives"`
	Detractors                int `json:"detractors"`
	BlankTextResponses        int `json:"blankTextResponses"`
	AnalyzedTextResponses     int `json:"analyzedTextResponses"`
	SuppressedGroups          int `json:"suppressedGroups"`
	PIIRedactions             int `json:"piiRedactions"`
	DroppedUngroundedEvidence int `json:"droppedUngroundedEvidence"`
}

// Reconcile verifies that all response-level counts sum consistently.
func (c AnalysisCounts) Reconcile() error {
	if c.Promoters+c.Passives+c.Detractors != c.ValidResponses {
		return fmt.Errorf("NPS bucket mismatch: %d+%d+%d != %d valid",
			c.Promoters, c.Passives, c.Detractors, c.ValidResponses)
	}
	if c.ValidResponses+c.InvalidResponses+c.DuplicatesSkipped != c.TotalReceived {
		return fmt.Errorf("batch total mismatch: %d+%d+%d != %d total",
			c.ValidResponses, c.InvalidResponses, c.DuplicatesSkipped, c.TotalReceived)
	}
	if c.BlankTextResponses+c.AnalyzedTextResponses != c.ValidResponses {
		return fmt.Errorf("text split mismatch: %d+%d != %d valid",
			c.BlankTextResponses, c.AnalyzedTextResponses, c.ValidResponses)
	}
	return nil
}

// SurveyAnalysis is the typed output contract for survey and NPS analysis.
type SurveyAnalysis struct {
	BatchID             string           `json:"batchID,omitempty"`
	NPS                 NPSResult        `json:"nps"`
	Themes              []Theme          `json:"themes"`
	SentimentSummary    SentimentSummary `json:"sentimentSummary"`
	Evidence            []Evidence       `json:"evidence"`
	Counts              AnalysisCounts   `json:"counts"`
	Warnings            []string         `json:"warnings,omitempty"`
	RequiresHumanReview bool             `json:"requiresHumanReview"`
}

// ThemeInputResponse is the scrubbed, text-bearing response passed to a ThemeAnalyzer.
type ThemeInputResponse struct {
	AnonymousID string      `json:"anonymousID"`
	Category    NPSCategory `json:"category"`
	Text        string      `json:"text"`
	Language    string      `json:"language,omitempty"`
}

// ThemeAnalysisRequest is the read-only batch payload sent to a ThemeAnalyzer.
type ThemeAnalysisRequest struct {
	BatchID        string               `json:"batchID,omitempty"`
	TargetLanguage string               `json:"targetLanguage"`
	Responses      []ThemeInputResponse `json:"responses"`
}

// ThemeAnalysisOutput is the qualitative result returned by a ThemeAnalyzer
// before deterministic grounding verification and small-sample suppression.
type ThemeAnalysisOutput struct {
	Themes           []Theme          `json:"themes"`
	SentimentSummary SentimentSummary `json:"sentimentSummary"`
	Evidence         []Evidence       `json:"evidence"`
}

// ThemeAnalyzer is the port interface decoupling qualitative LLM/ADK analysis
// from deterministic NPS calculation and privacy guardrails.
type ThemeAnalyzer interface {
	AnalyzeThemes(ctx context.Context, req ThemeAnalysisRequest) (ThemeAnalysisOutput, error)
}

// ClassifyScore maps an integer NPS score (0..10) to its official category.
func ClassifyScore(score int) (NPSCategory, error) {
	switch {
	case score < 0 || score > 10:
		return "", fmt.Errorf("%w: %d", ErrInvalidScore, score)
	case score >= 9:
		return CategoryPromoter, nil
	case score >= 7:
		return CategoryPassive, nil
	default:
		return CategoryDetractor, nil
	}
}
