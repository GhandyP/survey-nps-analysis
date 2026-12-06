package adapters

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"survey-nps-analysis/internal/domain"
)

var (
	emailPattern   = regexp.MustCompile(`(?i)\b[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}\b`)
	phonePattern   = regexp.MustCompile(`(?:\+?\d{1,3}[\s.\-]?)?(?:\(\d{2,4}\)[\s.\-]?|\d{2,4}[\s.\-])\d{3,4}(?:[\s.\-]\d{3,4})?`)
	isoDatePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

var spanishCueWords = map[string]struct{}{
	"aplicacion":  {},
	"atencion":    {},
	"ayuda":       {},
	"buena":       {},
	"bueno":       {},
	"caro":        {},
	"cliente":     {},
	"clientes":    {},
	"como":        {},
	"con":         {},
	"de":          {},
	"del":         {},
	"dificil":     {},
	"el":          {},
	"equipo":      {},
	"esta":        {},
	"excelente":   {},
	"facil":       {},
	"facturacion": {},
	"fue":         {},
	"funciona":    {},
	"gracias":     {},
	"la":          {},
	"las":         {},
	"lento":       {},
	"los":         {},
	"malo":        {},
	"mas":         {},
	"mejorar":     {},
	"muy":         {},
	"necesita":    {},
	"nuestro":     {},
	"para":        {},
	"pero":        {},
	"plataforma":  {},
	"por":         {},
	"precio":      {},
	"problemas":   {},
	"producto":    {},
	"que":         {},
	"rapido":      {},
	"recomendaria": {},
	"servicio":    {},
	"sin":         {},
	"son":         {},
	"soporte":     {},
	"tambien":     {},
	"una":         {},
	"usuario":     {},
	"usuarios":    {},
}

// ImportOptions configures survey import metadata and deterministic anonymization.
type ImportOptions struct {
	BatchID string
	Salt    string
}

// AnonymizeIdentifier deterministically hashes a raw respondent identifier
// (such as an email or user ID) with SHA-256 and salt into an opaque ID
// ("anon-" + first 12 hex characters). It never returns the raw identifier.
func AnonymizeIdentifier(rawID, salt string) string {
	normalized := strings.ToLower(strings.TrimSpace(rawID))
	if normalized == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(salt + ":" + normalized))
	return "anon-" + hex.EncodeToString(sum[:])[:12]
}

// DetectLanguage is a lightweight deterministic language tagger returning "es"
// for Spanish cues, "en" for English/default, or "" for blank text.
func DetectLanguage(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}

	for _, r := range strings.ToLower(trimmed) {
		switch r {
		case 'á', 'é', 'í', 'ó', 'ú', 'ñ', 'ü', '¿', '¡':
			return "es"
		}
	}

	words := strings.FieldsFunc(strings.ToLower(trimmed), func(r rune) bool {
		return !unicode.IsLetter(r)
	})
	for _, w := range words {
		if _, ok := spanishCueWords[w]; ok {
			return "es"
		}
	}

	return "en"
}

type rawJSONRecord struct {
	AnonymousID      string `json:"anonymousID"`
	AnonymousIDSnake string `json:"anonymous_id"`
	RespondentID     string `json:"respondent_id"`
	UserID           string `json:"user_id"`
	Email            string `json:"email"`
	RespondentEmail  string `json:"respondent_email"`
	Score            *int   `json:"score"`
	NPSScore         *int   `json:"nps_score"`
	Text             string `json:"text"`
	Comment          string `json:"comment"`
	Feedback         string `json:"feedback"`
	Language         string `json:"language"`
}

type rawJSONEnvelope struct {
	BatchID      string          `json:"batchID"`
	BatchIDSnake string          `json:"batch_id"`
	Responses    []rawJSONRecord `json:"responses"`
	Records      []rawJSONRecord `json:"records"`
}

// ImportJSON parses either a canonical SurveyBatch JSON payload or a raw survey
// export JSON payload, stripping direct PII fields and deterministically hashing
// raw identifiers when anonymousID is not already provided.
func ImportJSON(r io.Reader, opts ImportOptions) (domain.SurveyBatch, error) {
	if r == nil {
		return domain.SurveyBatch{}, errors.New("nil JSON reader")
	}

	data, err := io.ReadAll(r)
	if err != nil {
		return domain.SurveyBatch{}, fmt.Errorf("read JSON input: %w", err)
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return domain.SurveyBatch{}, errors.New("empty JSON input")
	}

	var (
		batchID string
		records []rawJSONRecord
	)

	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &records); err != nil {
			return domain.SurveyBatch{}, fmt.Errorf("decode JSON array: %w", err)
		}
	} else {
		var env rawJSONEnvelope
		if err := json.Unmarshal(trimmed, &env); err != nil {
			return domain.SurveyBatch{}, fmt.Errorf("decode JSON batch: %w", err)
		}
		batchID = firstNonEmpty(env.BatchID, env.BatchIDSnake)
		if len(env.Responses) > 0 {
			records = env.Responses
		} else {
			records = env.Records
		}
	}

	if opts.BatchID != "" {
		batchID = opts.BatchID
	}

	responses := make([]domain.SurveyResponse, 0, len(records))
	for i, rec := range records {
		scorePtr := rec.Score
		if scorePtr == nil {
			scorePtr = rec.NPSScore
		}
		if scorePtr == nil {
			return domain.SurveyBatch{}, fmt.Errorf("record %d: missing score", i)
		}

		anonID := firstNonEmpty(rec.AnonymousID, rec.AnonymousIDSnake)
		if anonID == "" {
			rawID := firstNonEmpty(rec.RespondentID, rec.UserID, rec.Email, rec.RespondentEmail)
			anonID = AnonymizeIdentifier(rawID, opts.Salt)
		}

		text := firstNonEmptyRaw(rec.Text, rec.Comment, rec.Feedback)
		lang := strings.ToLower(strings.TrimSpace(rec.Language))
		if lang == "" && strings.TrimSpace(text) != "" {
			lang = DetectLanguage(text)
		}

		responses = append(responses, domain.SurveyResponse{
			AnonymousID: anonID,
			Score:       *scorePtr,
			Text:        text,
			Language:    lang,
		})
	}

	return domain.SurveyBatch{
		BatchID:   batchID,
		Responses: responses,
	}, nil
}

// ImportCSV parses a CSV survey export with case-insensitive header
// normalization, strips PII columns, hashes raw identifiers into opaque
// anonymous IDs, and tags missing languages.
func ImportCSV(r io.Reader, opts ImportOptions) (domain.SurveyBatch, error) {
	if r == nil {
		return domain.SurveyBatch{}, errors.New("nil CSV reader")
	}

	reader := csv.NewReader(r)
	headers, err := reader.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return domain.SurveyBatch{}, errors.New("empty CSV input")
		}
		return domain.SurveyBatch{}, fmt.Errorf("read CSV header: %w", err)
	}

	colAnonID := -1
	colRespondentID := -1
	colUserID := -1
	colEmail := -1
	colRespondentEmail := -1
	colScore := -1
	colText := -1
	colLang := -1

	for i, h := range headers {
		norm := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\uFEFF")))
		switch norm {
		case "anonymous_id", "anonymousid":
			if colAnonID < 0 {
				colAnonID = i
			}
		case "respondent_id":
			if colRespondentID < 0 {
				colRespondentID = i
			}
		case "user_id":
			if colUserID < 0 {
				colUserID = i
			}
		case "email":
			if colEmail < 0 {
				colEmail = i
			}
		case "respondent_email":
			if colRespondentEmail < 0 {
				colRespondentEmail = i
			}
		case "score", "nps_score":
			if colScore < 0 {
				colScore = i
			}
		case "text", "comment", "feedback":
			if colText < 0 {
				colText = i
			}
		case "language", "lang":
			if colLang < 0 {
				colLang = i
			}
		}
	}

	if colScore < 0 {
		return domain.SurveyBatch{}, errors.New("CSV missing required score column (score or nps_score)")
	}

	responses := make([]domain.SurveyResponse, 0)
	rowNum := 1
	for {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return domain.SurveyBatch{}, fmt.Errorf("read CSV row %d: %w", rowNum+1, err)
		}
		rowNum++

		if isBlankRow(row) {
			continue
		}

		scoreStr := strings.TrimSpace(cellAt(row, colScore))
		score, err := strconv.Atoi(scoreStr)
		if err != nil {
			return domain.SurveyBatch{}, fmt.Errorf("CSV row %d: invalid integer score %q: %w", rowNum, scoreStr, err)
		}

		anonID := strings.TrimSpace(cellAt(row, colAnonID))
		if anonID == "" {
			rawID := firstNonEmpty(
				cellAt(row, colRespondentID),
				cellAt(row, colUserID),
				cellAt(row, colEmail),
				cellAt(row, colRespondentEmail),
			)
			anonID = AnonymizeIdentifier(rawID, opts.Salt)
		}

		text := cellAt(row, colText)
		lang := strings.ToLower(strings.TrimSpace(cellAt(row, colLang)))
		if lang == "" && strings.TrimSpace(text) != "" {
			lang = DetectLanguage(text)
		}

		responses = append(responses, domain.SurveyResponse{
			AnonymousID: anonID,
			Score:       score,
			Text:        text,
			Language:    lang,
		})
	}

	return domain.SurveyBatch{
		BatchID:   opts.BatchID,
		Responses: responses,
	}, nil
}

// DashboardReport is the read-only export payload gated by human review and
// privacy audit checks.
type DashboardReport struct {
	BatchID     string                `json:"batchID,omitempty"`
	GeneratedAt time.Time             `json:"generatedAt"`
	ReadOnly    bool                  `json:"readOnly"`
	Approval    domain.ReviewApproval `json:"approval"`
	Analysis    domain.SurveyAnalysis `json:"analysis"`
}

// ExportReport validates human review sign-off, count reconciliation, and
// privacy safety invariants before producing a read-only DashboardReport.
func ExportReport(analysis domain.SurveyAnalysis, approval domain.ReviewApproval, now time.Time) (DashboardReport, error) {
	if err := approval.Validate(); err != nil {
		return DashboardReport{}, err
	}
	if err := analysis.Counts.Reconcile(); err != nil {
		return DashboardReport{}, fmt.Errorf("count reconciliation failed: %w", err)
	}
	if err := auditPrivacy(analysis); err != nil {
		return DashboardReport{}, err
	}

	generatedAt := now.UTC()
	if now.IsZero() {
		generatedAt = time.Now().UTC()
	}

	return DashboardReport{
		BatchID:     analysis.BatchID,
		GeneratedAt: generatedAt,
		ReadOnly:    true,
		Approval:    approval,
		Analysis:    analysis,
	}, nil
}

func auditPrivacy(analysis domain.SurveyAnalysis) error {
	if containsPII(analysis.SentimentSummary.Summary) {
		return fmt.Errorf("%w: unredacted PII detected in sentiment summary", domain.ErrPrivacyViolation)
	}

	suppressedThemes := make(map[string]struct{})
	for _, theme := range analysis.Themes {
		if containsPII(theme.Name) {
			return fmt.Errorf("%w: unredacted PII detected in theme name", domain.ErrPrivacyViolation)
		}
		if containsPII(theme.Summary) {
			return fmt.Errorf("%w: unredacted PII detected in theme %q summary", domain.ErrPrivacyViolation, theme.Name)
		}
		if theme.Suppressed {
			suppressedThemes[strings.ToLower(strings.TrimSpace(theme.Name))] = struct{}{}
			if len(theme.AnonymousIDs) > 0 || theme.MentionCount > 0 {
				return fmt.Errorf("%w: suppressed theme %q exposes mention count or anonymous IDs", domain.ErrPrivacyViolation, theme.Name)
			}
		}
		for _, id := range theme.AnonymousIDs {
			if containsPII(id) {
				return fmt.Errorf("%w: unredacted PII detected in theme %q anonymousIDs", domain.ErrPrivacyViolation, theme.Name)
			}
		}
	}

	for _, ev := range analysis.Evidence {
		if _, isSuppressed := suppressedThemes[strings.ToLower(strings.TrimSpace(ev.Theme))]; isSuppressed {
			return fmt.Errorf("%w: evidence leaks quote for suppressed theme %q", domain.ErrPrivacyViolation, ev.Theme)
		}
		if containsPII(ev.Quote) {
			return fmt.Errorf("%w: unredacted PII detected in evidence quote for %s", domain.ErrPrivacyViolation, ev.AnonymousID)
		}
		if containsPII(ev.AnonymousID) {
			return fmt.Errorf("%w: unredacted PII detected in evidence anonymousID", domain.ErrPrivacyViolation)
		}
	}

	return nil
}

func containsPII(s string) bool {
	if strings.TrimSpace(s) == "" {
		return false
	}
	if emailPattern.MatchString(s) {
		return true
	}
	for _, match := range phonePattern.FindAllString(s, -1) {
		trimmed := strings.TrimSpace(match)
		if isoDatePattern.MatchString(trimmed) || countDigits(trimmed) < 7 {
			continue
		}
		return true
	}
	return false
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

// MarshalReportJSON serializes a DashboardReport as indented JSON.
func MarshalReportJSON(report DashboardReport) ([]byte, error) {
	return json.MarshalIndent(report, "", "  ")
}

// FormatMarkdownSummary renders a concise, human-readable Markdown summary of
// the reviewed DashboardReport.
func FormatMarkdownSummary(report DashboardReport) string {
	var b strings.Builder

	batchLabel := report.BatchID
	if batchLabel == "" {
		batchLabel = "unspecified"
	}

	fmt.Fprintf(&b, "# Survey & NPS Analysis Report (%s)\n\n", batchLabel)
	fmt.Fprintf(&b, "- Generated At: %s\n", report.GeneratedAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "- Mode: read-only=%t\n\n", report.ReadOnly)

	b.WriteString("## Official NPS\n\n")
	if report.Analysis.NPS.Suppressed {
		if report.Analysis.NPS.SuppressionReason != "" {
			fmt.Fprintf(&b, "- NPS: [SUPPRESSED] (%s)\n\n", report.Analysis.NPS.SuppressionReason)
		} else {
			b.WriteString("- NPS: [SUPPRESSED]\n\n")
		}
	} else {
		fmt.Fprintf(&b, "- NPS: %d (exact: %.2f)\n", report.Analysis.NPS.Score, report.Analysis.NPS.ScoreFloat)
		fmt.Fprintf(&b, "- Breakdown: Promoters %.1f%% | Passives %.1f%% | Detractors %.1f%%\n\n",
			report.Analysis.NPS.PromoterPct,
			report.Analysis.NPS.PassivePct,
			report.Analysis.NPS.DetractorPct,
		)
	}

	c := report.Analysis.Counts
	b.WriteString("## Reconciled Counts\n\n")
	fmt.Fprintf(&b, "- Total Received: %d (Valid: %d, Invalid: %d, Duplicates Skipped: %d)\n",
		c.TotalReceived, c.ValidResponses, c.InvalidResponses, c.DuplicatesSkipped)
	fmt.Fprintf(&b, "- NPS Buckets: Promoters %d | Passives %d | Detractors %d\n",
		c.Promoters, c.Passives, c.Detractors)
	fmt.Fprintf(&b, "- Text Split: Analyzed %d | Blank %d\n",
		c.AnalyzedTextResponses, c.BlankTextResponses)
	fmt.Fprintf(&b, "- Privacy Guardrails: Suppressed Groups %d | PII Redactions %d | Dropped Ungrounded Evidence %d\n\n",
		c.SuppressedGroups, c.PIIRedactions, c.DroppedUngroundedEvidence)

	if report.Analysis.SentimentSummary.Overall != "" || report.Analysis.SentimentSummary.Summary != "" {
		b.WriteString("## Sentiment Summary\n\n")
		fmt.Fprintf(&b, "- Overall: %s\n", report.Analysis.SentimentSummary.Overall)
		if report.Analysis.SentimentSummary.Summary != "" {
			fmt.Fprintf(&b, "- Summary: %s\n", report.Analysis.SentimentSummary.Summary)
		}
		fmt.Fprintf(&b, "- Mentions: Positive %d | Neutral %d | Negative %d\n\n",
			report.Analysis.SentimentSummary.PositiveMentions,
			report.Analysis.SentimentSummary.NeutralMentions,
			report.Analysis.SentimentSummary.NegativeMentions,
		)
	}

	b.WriteString("## Themes\n\n")
	if len(report.Analysis.Themes) == 0 {
		b.WriteString("- None\n\n")
	} else {
		for _, theme := range report.Analysis.Themes {
			if theme.Suppressed {
				reason := theme.SuppressionReason
				if reason == "" {
					reason = "privacy policy"
				}
				fmt.Fprintf(&b, "- **%s** [SUPPRESSED] (%s): %s\n", theme.Name, reason, theme.Summary)
			} else {
				fmt.Fprintf(&b, "- **%s** (%s, %d mentions): %s\n", theme.Name, theme.Sentiment, theme.MentionCount, theme.Summary)
			}
		}
		b.WriteString("\n")
	}

	b.WriteString("## Grounded Anonymous Evidence\n\n")
	if len(report.Analysis.Evidence) == 0 {
		b.WriteString("- None\n\n")
	} else {
		for _, ev := range report.Analysis.Evidence {
			langSuffix := ""
			if ev.Language != "" {
				langSuffix = fmt.Sprintf(", lang=%s", ev.Language)
			}
			fmt.Fprintf(&b, "- [%s] (%s, %s%s): %q\n", ev.AnonymousID, ev.Theme, ev.Sentiment, langSuffix, ev.Quote)
		}
		b.WriteString("\n")
	}

	b.WriteString("## Reviewer Sign-Off\n\n")
	fmt.Fprintf(&b, "- Reviewer ID: %s\n", report.Approval.ReviewerID)
	fmt.Fprintf(&b, "- Approved At: %s\n", report.Approval.ApprovedAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "- Privacy Checked: %t\n", report.Approval.PrivacyChecked)
	fmt.Fprintf(&b, "- Interpretation Checked: %t\n", report.Approval.InterpretationChecked)
	if strings.TrimSpace(report.Approval.Notes) != "" {
		fmt.Fprintf(&b, "- Notes: %s\n", report.Approval.Notes)
	}

	return b.String()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func firstNonEmptyRaw(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func cellAt(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return row[idx]
}

func isBlankRow(row []string) bool {
	for _, cell := range row {
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}
