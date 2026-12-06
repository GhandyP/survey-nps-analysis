package main

import "survey-nps-analysis/internal/domain"

// Domain contract aliases exposed in package main to keep the README target
// layout (schema.go, analysis.go, adapters/survey.go) while preserving clean
// Hexagonal dependency direction (adapters -> internal/domain).
type (
	NPSCategory          = domain.NPSCategory
	DuplicatePolicy      = domain.DuplicatePolicy
	SurveyResponse       = domain.SurveyResponse
	SurveyBatch          = domain.SurveyBatch
	AnalysisPolicy       = domain.AnalysisPolicy
	ReviewApproval       = domain.ReviewApproval
	NPSResult            = domain.NPSResult
	Evidence             = domain.Evidence
	Theme                = domain.Theme
	SentimentSummary     = domain.SentimentSummary
	AnalysisCounts       = domain.AnalysisCounts
	SurveyAnalysis       = domain.SurveyAnalysis
	ThemeInputResponse   = domain.ThemeInputResponse
	ThemeAnalysisRequest = domain.ThemeAnalysisRequest
	ThemeAnalysisOutput  = domain.ThemeAnalysisOutput
	ThemeAnalyzer        = domain.ThemeAnalyzer
)

const (
	CategoryPromoter   = domain.CategoryPromoter
	CategoryPassive    = domain.CategoryPassive
	CategoryDetractor  = domain.CategoryDetractor
	DuplicateKeepFirst = domain.DuplicateKeepFirst
	DuplicateReject    = domain.DuplicateReject
)

var (
	ErrInvalidBatch     = domain.ErrInvalidBatch
	ErrMissingAnonymous = domain.ErrMissingAnonymous
	ErrInvalidScore     = domain.ErrInvalidScore
	ErrDuplicateID      = domain.ErrDuplicateID
	ErrReviewRequired   = domain.ErrReviewRequired
	ErrPrivacyViolation = domain.ErrPrivacyViolation

	DefaultAnalysisPolicy = domain.DefaultAnalysisPolicy
	ClassifyScore         = domain.ClassifyScore
)
