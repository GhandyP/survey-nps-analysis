package main

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

const (
	redactedEmailPlaceholder = "[REDACTED_EMAIL]"
	redactedPhonePlaceholder = "[REDACTED_PHONE]"
)

var (
	emailPattern   = regexp.MustCompile(`(?i)\b[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}\b`)
	phonePattern   = regexp.MustCompile(`(?:\+?\d{1,3}[\s.\-]?)?(?:\(\d{2,4}\)[\s.\-]?|\d{2,4}[\s.\-])\d{3,4}(?:[\s.\-]\d{3,4})?`)
	isoDatePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// ScrubPII deterministically redacts email addresses and phone numbers from
// survey response text before it is passed to qualitative LLM analysis.
func ScrubPII(text string) (string, int) {
	redactions := 0

	scrubbed := emailPattern.ReplaceAllStringFunc(text, func(_ string) string {
		redactions++
		return redactedEmailPlaceholder
	})

	scrubbed = phonePattern.ReplaceAllStringFunc(scrubbed, func(match string) string {
		trimmed := strings.TrimSpace(match)
		if isoDatePattern.MatchString(trimmed) || countDigits(trimmed) < 7 {
			return match
		}
		redactions++
		return redactedPhonePlaceholder
	})

	return scrubbed, redactions
}

func countDigits(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsDigit(r) {
			n++
		}
	}
	return n
}

// CalculateNPS computes the official deterministic Net Promoter Score and
// enforces small-sample suppression when valid responses are below MinGroupSize.
func CalculateNPS(promoters, passives, detractors int, policy AnalysisPolicy) NPSResult {
	policy = policy.Normalize()
	valid := promoters + passives + detractors

	if valid <= 0 {
		return NPSResult{
			Suppressed:        true,
			SuppressionReason: "no valid responses available for NPS calculation",
		}
	}

	if valid < policy.MinGroupSize {
		return NPSResult{
			Suppressed:        true,
			SuppressionReason: fmt.Sprintf("valid response count is below minimum group size (%d)", policy.MinGroupSize),
		}
	}

	total := float64(valid)
	promoterPct := (float64(promoters) / total) * 100
	passivePct := (float64(passives) / total) * 100
	detractorPct := (float64(detractors) / total) * 100
	scoreFloat := (float64(promoters-detractors) / total) * 100

	return NPSResult{
		Score:        int(math.Round(scoreFloat)),
		ScoreFloat:   scoreFloat,
		PromoterPct:  promoterPct,
		PassivePct:   passivePct,
		DetractorPct: detractorPct,
		Suppressed:   false,
	}
}

// VerifyAndGroundThemes deterministically verifies untrusted LLM theme output
// against the scrubbed input responses, enforces k-anonymity small-sample
// suppression on themes, strips quotes from suppressed themes, and recomputes
// sentiment mention counts from surviving grounded evidence.
//
// Return order: (themes, evidence, sentiment, suppressedGroups, droppedEvidence, warnings).
func VerifyAndGroundThemes(
	raw ThemeAnalysisOutput,
	validByID map[string]ThemeInputResponse,
	policy AnalysisPolicy,
) ([]Theme, []Evidence, SentimentSummary, int, int, []string) {
	policy = policy.Normalize()

	var (
		warnings         []string
		suppressedGroups int
		droppedEvidence  int
	)

	// Step 1: Verify every evidence item is grounded in a real respondent's text.
	groundedEvidence := make([]Evidence, 0, len(raw.Evidence))
	for _, ev := range raw.Evidence {
		id := strings.TrimSpace(ev.AnonymousID)
		quote := strings.TrimSpace(ev.Quote)

		resp, ok := validByID[id]
		if !ok {
			droppedEvidence++
			warnings = append(warnings, fmt.Sprintf("dropped evidence for unknown anonymousID %q", ev.AnonymousID))
			continue
		}

		if quote == "" || !strings.Contains(strings.ToLower(resp.Text), strings.ToLower(quote)) {
			droppedEvidence++
			warnings = append(warnings, fmt.Sprintf("dropped ungrounded quote for anonymousID %q in theme %q", id, ev.Theme))
			continue
		}

		lang := strings.TrimSpace(ev.Language)
		if lang == "" {
			lang = resp.Language
		}

		groundedEvidence = append(groundedEvidence, Evidence{
			AnonymousID: id,
			Quote:       quote,
			Theme:       strings.TrimSpace(ev.Theme),
			Sentiment:   strings.TrimSpace(ev.Sentiment),
			Language:    lang,
		})
	}

	// Step 2: Deduplicate and filter theme respondent IDs, preserving multi-theme
	// overlap and enforcing k-anonymity small-sample suppression.
	suppressedThemes := make(map[string]struct{})
	allowedThemeMembers := make(map[string]map[string]struct{})
	themes := make([]Theme, 0, len(raw.Themes))

	for _, t := range raw.Themes {
		seen := make(map[string]struct{}, len(t.AnonymousIDs))
		uniqueIDs := make([]string, 0, len(t.AnonymousIDs))

		for _, rawID := range t.AnonymousIDs {
			id := strings.TrimSpace(rawID)
			if _, ok := validByID[id]; !ok {
				warnings = append(warnings, fmt.Sprintf("removed unknown anonymousID %q from theme %q", rawID, t.Name))
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			uniqueIDs = append(uniqueIDs, id)
		}
		sort.Strings(uniqueIDs)

		verified := Theme{
			Name:      strings.TrimSpace(t.Name),
			Summary:   strings.TrimSpace(t.Summary),
			Sentiment: strings.TrimSpace(t.Sentiment),
		}
		themeKey := strings.ToLower(verified.Name)

		if len(uniqueIDs) < policy.MinGroupSize {
			verified.Suppressed = true
			verified.MentionCount = 0
			verified.AnonymousIDs = nil
			verified.SuppressionReason = fmt.Sprintf(
				"theme respondent count is below minimum group size (%d)",
				policy.MinGroupSize,
			)
			suppressedGroups++
			suppressedThemes[themeKey] = struct{}{}
			warnings = append(warnings, fmt.Sprintf("suppressed small theme %q (below minGroupSize %d)", verified.Name, policy.MinGroupSize))
		} else {
			verified.Suppressed = false
			verified.MentionCount = len(uniqueIDs)
			verified.AnonymousIDs = uniqueIDs
			if allowedThemeMembers[themeKey] == nil {
				allowedThemeMembers[themeKey] = make(map[string]struct{}, len(uniqueIDs))
			}
			for _, id := range uniqueIDs {
				allowedThemeMembers[themeKey][id] = struct{}{}
			}
		}

		themes = append(themes, verified)
	}

	// Step 3: Enforce allowlist of surviving non-suppressed themes and grounded
	// respondent membership so unlisted/renamed or suppressed themes cannot leak.
	survivingEvidence := make([]Evidence, 0, len(groundedEvidence))
	for _, ev := range groundedEvidence {
		themeKey := strings.ToLower(strings.TrimSpace(ev.Theme))
		if _, isSuppressed := suppressedThemes[themeKey]; isSuppressed {
			continue
		}
		members, allowed := allowedThemeMembers[themeKey]
		if !allowed {
			droppedEvidence++
			warnings = append(warnings, fmt.Sprintf("dropped evidence referencing unlisted theme %q for anonymousID %q", ev.Theme, ev.AnonymousID))
			continue
		}
		if _, isMember := members[ev.AnonymousID]; !isMember {
			droppedEvidence++
			warnings = append(warnings, fmt.Sprintf("dropped evidence for anonymousID %q not grounded in theme %q", ev.AnonymousID, ev.Theme))
			continue
		}
		survivingEvidence = append(survivingEvidence, ev)
	}

	// Step 4: Recompute sentiment mention counts from surviving grounded evidence
	// while preserving Overall and Summary.
	sentiment := SentimentSummary{
		Overall: raw.SentimentSummary.Overall,
		Summary: raw.SentimentSummary.Summary,
	}
	for _, ev := range survivingEvidence {
		switch strings.ToLower(strings.TrimSpace(ev.Sentiment)) {
		case "positive":
			sentiment.PositiveMentions++
		case "neutral":
			sentiment.NeutralMentions++
		case "negative":
			sentiment.NegativeMentions++
		}
	}

	return themes, survivingEvidence, sentiment, suppressedGroups, droppedEvidence, warnings
}

// AnalyzeBatch runs the end-to-end deterministic NPS calculation, PII scrubbing,
// optional qualitative theme analysis, grounding verification, small-sample
// suppression, and count reconciliation over an anonymous survey batch.
func AnalyzeBatch(
	ctx context.Context,
	batch SurveyBatch,
	policy AnalysisPolicy,
	analyzer ThemeAnalyzer,
) (SurveyAnalysis, error) {
	policy = policy.Normalize()

	counts := AnalysisCounts{
		TotalReceived: len(batch.Responses),
	}
	seenIDs := make(map[string]struct{}, len(batch.Responses))
	themeInputs := make([]ThemeInputResponse, 0, len(batch.Responses))
	validByID := make(map[string]ThemeInputResponse, len(batch.Responses))
	var warnings []string

	for i, resp := range batch.Responses {
		id := strings.TrimSpace(resp.AnonymousID)
		if id == "" {
			counts.InvalidResponses++
			warnings = append(warnings, fmt.Sprintf("response at index %d has blank anonymousID", i))
			continue
		}

		if _, exists := seenIDs[id]; exists {
			if policy.DuplicatePolicy == DuplicateReject {
				return SurveyAnalysis{}, fmt.Errorf("%w: %s", ErrDuplicateID, id)
			}
			counts.DuplicatesSkipped++
			warnings = append(warnings, fmt.Sprintf("skipped duplicate anonymousID %q", id))
			continue
		}
		seenIDs[id] = struct{}{}

		category, err := ClassifyScore(resp.Score)
		if err != nil {
			counts.InvalidResponses++
			warnings = append(warnings, fmt.Sprintf("invalid score %d for anonymousID %q", resp.Score, id))
			continue
		}

		counts.ValidResponses++
		switch category {
		case CategoryPromoter:
			counts.Promoters++
		case CategoryPassive:
			counts.Passives++
		case CategoryDetractor:
			counts.Detractors++
		}

		trimmedText := strings.TrimSpace(resp.Text)
		if trimmedText == "" {
			counts.BlankTextResponses++
			continue
		}

		text := trimmedText
		if policy.ScrubPII {
			scrubbed, redactions := ScrubPII(text)
			text = scrubbed
			counts.PIIRedactions += redactions
		}

		input := ThemeInputResponse{
			AnonymousID: id,
			Category:    category,
			Text:        text,
			Language:    strings.TrimSpace(resp.Language),
		}
		themeInputs = append(themeInputs, input)
		validByID[id] = input
		counts.AnalyzedTextResponses++
	}

	nps := CalculateNPS(counts.Promoters, counts.Passives, counts.Detractors, policy)
	themes := []Theme{}
	evidence := []Evidence{}
	sentiment := SentimentSummary{}

	if nps.Suppressed {
		counts.SuppressedGroups++
		warnings = append(warnings, fmt.Sprintf("batch suppressed: %s", nps.SuppressionReason))
	} else if analyzer != nil && len(themeInputs) > 0 {
		raw, err := analyzer.AnalyzeThemes(ctx, ThemeAnalysisRequest{
			BatchID:        batch.BatchID,
			TargetLanguage: policy.TargetThemeLanguage,
			Responses:      themeInputs,
		})
		if err != nil {
			return SurveyAnalysis{}, fmt.Errorf("analyze themes: %w", err)
		}

		var (
			suppressed    int
			dropped       int
			themeWarnings []string
		)
		themes, evidence, sentiment, suppressed, dropped, themeWarnings = VerifyAndGroundThemes(raw, validByID, policy)
		counts.SuppressedGroups += suppressed
		counts.DroppedUngroundedEvidence += dropped
		warnings = append(warnings, themeWarnings...)
	}

	if err := counts.Reconcile(); err != nil {
		return SurveyAnalysis{}, fmt.Errorf("reconcile counts: %w", err)
	}

	return SurveyAnalysis{
		BatchID:             batch.BatchID,
		NPS:                 nps,
		Themes:              themes,
		SentimentSummary:    sentiment,
		Evidence:            evidence,
		Counts:              counts,
		Warnings:            warnings,
		RequiresHumanReview: true,
	}, nil
}
