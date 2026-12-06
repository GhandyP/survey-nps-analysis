package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"google.golang.org/adk/agent"
	"google.golang.org/adk/agent/llmagent"
	"google.golang.org/adk/model"
	"google.golang.org/adk/model/gemini"
	"google.golang.org/adk/runner"
	"google.golang.org/adk/session"
	"google.golang.org/genai"
)

const (
	// DefaultADKModel is the default Gemini model used for ADK theme analysis.
	DefaultADKModel = "gemini-flash-latest"

	defaultADKAppName     = "case_52_survey_nps_analysis"
	adkThemeAgentName     = "case_52_survey_theme_analyzer"
	defaultBatchSessionID = "batch-default"
	defaultADKUserID      = "survey-pipeline"
)

const adkThemeAnalysisInstruction = `You are a read-only survey theme and sentiment analyst.
Analyze the supplied JSON batch of scrubbed, anonymous survey responses and return strictly valid JSON matching the required output schema.

Rules:
1. Group recurring topics into clear, concise theme names in the requested targetLanguage (default English).
2. Preserve multi-theme overlap: when a single response mentions multiple topics, include its anonymousID under each relevant theme.
3. Summarize overall sentiment and count positive, neutral, and negative mentions.
4. Extract verbatim grounded quotes directly from each respondent's text in their original language, linked ONLY to the exact anonymousID values present in the input payload.
5. Never invent, alter, or guess anonymousID values.
6. Never compute or override official NPS scores.
7. Never expose, infer, or reconstruct any respondent identity or personal information.
8. Return JSON only, with no extra commentary.`

// ADKConfig configures the ADK Go theme analyzer.
type ADKConfig struct {
	APIKey    string
	ModelName string
	AppName   string
}

// LoadADKConfigFromEnv loads ADK configuration from environment variables.
// It reads GOOGLE_API_KEY and ADK_MODEL (defaulting to DefaultADKModel).
func LoadADKConfigFromEnv() ADKConfig {
	modelName := strings.TrimSpace(os.Getenv("ADK_MODEL"))
	if modelName == "" {
		modelName = DefaultADKModel
	}
	return ADKConfig{
		APIKey:    strings.TrimSpace(os.Getenv("GOOGLE_API_KEY")),
		ModelName: modelName,
		AppName:   defaultADKAppName,
	}
}

// ThemeAnalysisOutputSchema returns the strict structured JSON schema for
// ThemeAnalysisOutput (themes, sentimentSummary, evidence).
func ThemeAnalysisOutputSchema() *genai.Schema {
	return &genai.Schema{
		Type:     genai.TypeObject,
		Required: []string{"themes", "sentimentSummary", "evidence"},
		Properties: map[string]*genai.Schema{
			"themes": {
				Type:        genai.TypeArray,
				Description: "Grouped recurring survey themes with privacy-safe anonymous attribution.",
				Items: &genai.Schema{
					Type:     genai.TypeObject,
					Required: []string{"name", "summary", "sentiment", "mentionCount", "anonymousIDs"},
					Properties: map[string]*genai.Schema{
						"name": {
							Type:        genai.TypeString,
							Description: "Concise normalized theme name.",
						},
						"summary": {
							Type:        genai.TypeString,
							Description: "Short qualitative summary of feedback for this theme.",
						},
						"sentiment": {
							Type:        genai.TypeString,
							Description: "Theme sentiment: positive, neutral, negative, or mixed.",
							Enum:        []string{"positive", "neutral", "negative", "mixed"},
						},
						"mentionCount": {
							Type:        genai.TypeInteger,
							Description: "Number of responses mentioning this theme.",
						},
						"anonymousIDs": {
							Type:        genai.TypeArray,
							Description: "Supplied anonymousID values referencing this theme.",
							Items: &genai.Schema{
								Type: genai.TypeString,
							},
						},
					},
				},
			},
			"sentimentSummary": {
				Type:        genai.TypeObject,
				Description: "Overall qualitative sentiment summary across analyzed responses.",
				Required:    []string{"overall", "summary", "positiveMentions", "neutralMentions", "negativeMentions"},
				Properties: map[string]*genai.Schema{
					"overall": {
						Type:        genai.TypeString,
						Description: "Overall sentiment classification: positive, neutral, negative, or mixed.",
						Enum:        []string{"positive", "neutral", "negative", "mixed"},
					},
					"summary": {
						Type:        genai.TypeString,
						Description: "Brief qualitative overview of sentiment across the batch.",
					},
					"positiveMentions": {
						Type:        genai.TypeInteger,
						Description: "Count of positive responses analyzed.",
					},
					"neutralMentions": {
						Type:        genai.TypeInteger,
						Description: "Count of neutral responses analyzed.",
					},
					"negativeMentions": {
						Type:        genai.TypeInteger,
						Description: "Count of negative responses analyzed.",
					},
				},
			},
			"evidence": {
				Type:        genai.TypeArray,
				Description: "Verbatim grounded quotes linked strictly to supplied anonymousID values.",
				Items: &genai.Schema{
					Type:     genai.TypeObject,
					Required: []string{"anonymousID", "quote", "theme", "sentiment"},
					Properties: map[string]*genai.Schema{
						"anonymousID": {
							Type:        genai.TypeString,
							Description: "Exact supplied anonymousID from the input batch.",
						},
						"quote": {
							Type:        genai.TypeString,
							Description: "Verbatim substring quote from the respondent's text.",
						},
						"theme": {
							Type:        genai.TypeString,
							Description: "Theme name associated with this quote.",
						},
						"sentiment": {
							Type:        genai.TypeString,
							Description: "Sentiment of the quote: positive, neutral, or negative.",
							Enum:        []string{"positive", "neutral", "negative"},
						},
						"language": {
							Type:        genai.TypeString,
							Description: "Optional ISO language code of the original quote.",
						},
					},
				},
			},
		},
	}
}

// ADKThemeAnalyzer implements ThemeAnalyzer backed by a read-only ADK Go
// structured-output batch session with zero registered write tools.
type ADKThemeAnalyzer struct {
	runner    *runner.Runner
	appName   string
	agentName string
	toolCount int
}

// NewADKThemeAnalyzer constructs an ADKThemeAnalyzer connected to Gemini via ADK Go.
func NewADKThemeAnalyzer(ctx context.Context, cfg ADKConfig) (*ADKThemeAnalyzer, error) {
	apiKey := strings.TrimSpace(cfg.APIKey)
	if apiKey == "" {
		return nil, errors.New("GOOGLE_API_KEY is required to initialize ADKThemeAnalyzer")
	}

	modelName := strings.TrimSpace(cfg.ModelName)
	if modelName == "" {
		modelName = DefaultADKModel
	}

	llm, err := gemini.NewModel(ctx, modelName, &genai.ClientConfig{
		APIKey: apiKey,
	})
	if err != nil {
		return nil, fmt.Errorf("create gemini model %q: %w", modelName, err)
	}

	cfg.APIKey = apiKey
	cfg.ModelName = modelName
	return NewADKThemeAnalyzerWithModel(llm, cfg)
}

// NewADKThemeAnalyzerWithModel constructs an ADKThemeAnalyzer using an injected model.LLM.
// It registers zero tools or toolsets and disallows agent transfers.
func NewADKThemeAnalyzerWithModel(llm model.LLM, cfg ADKConfig) (*ADKThemeAnalyzer, error) {
	if llm == nil {
		return nil, errors.New("model.LLM must not be nil")
	}

	appName := strings.TrimSpace(cfg.AppName)
	if appName == "" {
		appName = defaultADKAppName
	}

	agentCfg := llmagent.Config{
		Name:                     adkThemeAgentName,
		Description:              "Read-only survey theme and sentiment analyzer with grounded anonymous evidence.",
		Model:                    llm,
		Instruction:              adkThemeAnalysisInstruction,
		OutputSchema:             ThemeAnalysisOutputSchema(),
		Tools:                    nil,
		Toolsets:                 nil,
		DisallowTransferToParent: true,
		DisallowTransferToPeers:  true,
	}

	ag, err := llmagent.New(agentCfg)
	if err != nil {
		return nil, fmt.Errorf("create ADK theme agent: %w", err)
	}

	r, err := runner.New(runner.Config{
		AppName:           appName,
		Agent:             ag,
		SessionService:    session.InMemoryService(),
		AutoCreateSession: true,
	})
	if err != nil {
		return nil, fmt.Errorf("create ADK runner: %w", err)
	}

	return &ADKThemeAnalyzer{
		runner:    r,
		appName:   appName,
		agentName: agentCfg.Name,
		toolCount: len(agentCfg.Tools) + len(agentCfg.Toolsets),
	}, nil
}

// ToolCount reports the number of tools/toolsets registered on the underlying ADK agent.
func (a *ADKThemeAnalyzer) ToolCount() int {
	return a.toolCount
}

// AnalyzeThemes runs a single read-only ADK batch session over the scrubbed
// responses and parses the structured JSON ThemeAnalysisOutput.
func (a *ADKThemeAnalyzer) AnalyzeThemes(ctx context.Context, req ThemeAnalysisRequest) (ThemeAnalysisOutput, error) {
	if len(req.Responses) == 0 {
		return ThemeAnalysisOutput{
			Themes: []Theme{},
			SentimentSummary: SentimentSummary{
				Overall: "neutral",
				Summary: "No text responses provided for theme analysis.",
			},
			Evidence: []Evidence{},
		}, nil
	}

	payload, err := json.Marshal(req)
	if err != nil {
		return ThemeAnalysisOutput{}, fmt.Errorf("marshal theme analysis request: %w", err)
	}

	sessionID := strings.TrimSpace(req.BatchID)
	if sessionID == "" {
		sessionID = defaultBatchSessionID
	}

	msg := genai.NewContentFromText(string(payload), genai.RoleUser)

	var finalText string
	var lastText string
	for event, runErr := range a.runner.Run(ctx, defaultADKUserID, sessionID, msg, agent.RunConfig{}) {
		if runErr != nil {
			return ThemeAnalysisOutput{}, fmt.Errorf("ADK runner execution failed: %w", runErr)
		}
		if event == nil {
			continue
		}
		if event.ErrorCode != "" || event.ErrorMessage != "" {
			return ThemeAnalysisOutput{}, fmt.Errorf("ADK agent error (%s): %s", event.ErrorCode, event.ErrorMessage)
		}
		if event.Partial || event.Content == nil {
			continue
		}

		text := extractEventText(event.Content)
		if text == "" {
			continue
		}
		lastText = text
		if event.IsFinalResponse() {
			finalText = text
		}
	}

	raw := finalText
	if raw == "" {
		raw = lastText
	}

	out, err := parseThemeAnalysisJSON(raw)
	if err != nil {
		return ThemeAnalysisOutput{}, fmt.Errorf("parse ADK theme analysis output: %w", err)
	}
	return out, nil
}

func extractEventText(content *genai.Content) string {
	if content == nil {
		return ""
	}
	var b strings.Builder
	for _, part := range content.Parts {
		if part != nil && part.Text != "" {
			b.WriteString(part.Text)
		}
	}
	return strings.TrimSpace(b.String())
}

// parseThemeAnalysisJSON parses raw or markdown-fenced JSON into ThemeAnalysisOutput.
func parseThemeAnalysisJSON(raw string) (ThemeAnalysisOutput, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return ThemeAnalysisOutput{}, errors.New("empty theme analysis JSON payload")
	}

	if strings.HasPrefix(cleaned, "```") {
		if idx := strings.Index(cleaned, "\n"); idx != -1 {
			cleaned = cleaned[idx+1:]
		} else {
			cleaned = strings.TrimPrefix(cleaned, "```json")
			cleaned = strings.TrimPrefix(cleaned, "```")
		}
		cleaned = strings.TrimSpace(cleaned)
		cleaned = strings.TrimSuffix(cleaned, "```")
		cleaned = strings.TrimSpace(cleaned)
	}

	var out ThemeAnalysisOutput
	if err := json.Unmarshal([]byte(cleaned), &out); err != nil {
		return ThemeAnalysisOutput{}, fmt.Errorf("invalid theme analysis JSON: %w", err)
	}
	if out.Themes == nil {
		out.Themes = []Theme{}
	}
	if out.Evidence == nil {
		out.Evidence = []Evidence{}
	}
	return out, nil
}

type heuristicThemeRule struct {
	name     string
	summary  string
	keywords []string
}

var defaultHeuristicThemeRules = []heuristicThemeRule{
	{
		name:    "Onboarding",
		summary: "Feedback regarding initial setup, registration, and onboarding flow.",
		keywords: []string{
			"onboarding", "setup", "getting started", "tutorial", "walkthrough",
			"configuración", "configuracion", "registro", "inicio", "alta",
		},
	},
	{
		name:    "Pricing",
		summary: "Feedback regarding pricing tiers, billing, and perceived value.",
		keywords: []string{
			"price", "pricing", "cost", "expensive", "cheap", "billing", "subscription",
			"precio", "precios", "costo", "caro", "facturación", "facturacion", "tarifa", "suscripción", "suscripcion",
		},
	},
	{
		name:    "Support",
		summary: "Feedback regarding customer support responsiveness and assistance.",
		keywords: []string{
			"support", "helpdesk", "ticket", "response time", "customer service",
			"soporte", "ayuda", "atención", "atencion", "servicio al cliente",
		},
	},
	{
		name:    "Mobile Export",
		summary: "Feedback regarding mobile experience and exporting reports or files.",
		keywords: []string{
			"mobile", "export", "csv", "pdf", "download",
			"móvil", "movil", "exportar", "exportación", "exportacion", "descargar", "informe",
		},
	},
	{
		name:    "Reliability",
		summary: "Feedback regarding stability, performance, bugs, and outages.",
		keywords: []string{
			"crash", "bug", "slow", "downtime", "outage", "reliable", "stability", "performance", "error",
			"lento", "caída", "caida", "falla", "fallo", "estable", "estabilidad", "rendimiento", "confiable",
		},
	},
}

// HeuristicThemeAnalyzer is a deterministic offline ThemeAnalyzer with zero
// network or API dependencies. It supports English and Spanish keyword matching
// and multi-theme overlap while preserving verbatim grounded quotes.
type HeuristicThemeAnalyzer struct {
	rules []heuristicThemeRule
}

// NewHeuristicThemeAnalyzer creates a deterministic offline HeuristicThemeAnalyzer.
func NewHeuristicThemeAnalyzer() *HeuristicThemeAnalyzer {
	rules := make([]heuristicThemeRule, len(defaultHeuristicThemeRules))
	copy(rules, defaultHeuristicThemeRules)
	return &HeuristicThemeAnalyzer{rules: rules}
}

// AnalyzeThemes groups responses by keyword rules, supports multi-theme overlap,
// extracts verbatim grounded quotes, and summarizes qualitative sentiment.
func (h *HeuristicThemeAnalyzer) AnalyzeThemes(_ context.Context, req ThemeAnalysisRequest) (ThemeAnalysisOutput, error) {
	if len(req.Responses) == 0 {
		return ThemeAnalysisOutput{
			Themes: []Theme{},
			SentimentSummary: SentimentSummary{
				Overall: "neutral",
				Summary: "No text responses available for qualitative analysis.",
			},
			Evidence: []Evidence{},
		}, nil
	}

	type themeAccumulator struct {
		name    string
		summary string
		ids     []string
		pos     int
		neu     int
		neg     int
	}

	// Preserve deterministic rule order plus fallback "General Feedback".
	order := make([]string, 0, len(h.rules)+1)
	accByName := make(map[string]*themeAccumulator, len(h.rules)+1)
	for _, rule := range h.rules {
		order = append(order, rule.name)
		accByName[rule.name] = &themeAccumulator{
			name:    rule.name,
			summary: rule.summary,
		}
	}
	const fallbackTheme = "General Feedback"
	order = append(order, fallbackTheme)
	accByName[fallbackTheme] = &themeAccumulator{
		name:    fallbackTheme,
		summary: "General customer comments not tied to a specific product theme.",
	}

	var (
		evidence []Evidence
		posCount int
		neuCount int
		negCount int
	)

	for _, resp := range req.Responses {
		quote := strings.TrimSpace(resp.Text)
		if quote == "" {
			continue
		}

		sentiment := sentimentFromCategory(resp.Category)
		switch sentiment {
		case "positive":
			posCount++
		case "negative":
			negCount++
		default:
			neuCount++
		}

		lowerText := strings.ToLower(quote)
		var matched []string
		for _, rule := range h.rules {
			if matchesAnyKeyword(lowerText, rule.keywords) {
				matched = append(matched, rule.name)
			}
		}
		if len(matched) == 0 {
			matched = []string{fallbackTheme}
		}

		for _, themeName := range matched {
			acc := accByName[themeName]
			acc.ids = append(acc.ids, resp.AnonymousID)
			switch sentiment {
			case "positive":
				acc.pos++
			case "negative":
				acc.neg++
			default:
				acc.neu++
			}
			evidence = append(evidence, Evidence{
				AnonymousID: resp.AnonymousID,
				Quote:       quote,
				Theme:       themeName,
				Sentiment:   sentiment,
				Language:    resp.Language,
			})
		}
	}

	themes := make([]Theme, 0, len(order))
	for _, name := range order {
		acc := accByName[name]
		if len(acc.ids) == 0 {
			continue
		}
		themes = append(themes, Theme{
			Name:         acc.name,
			Summary:      acc.summary,
			Sentiment:    aggregateSentiment(acc.pos, acc.neu, acc.neg),
			MentionCount: len(acc.ids),
			AnonymousIDs: acc.ids,
		})
	}

	overall := aggregateSentiment(posCount, neuCount, negCount)
	summary := fmt.Sprintf("Analyzed %d text responses across %d themes (%d positive, %d neutral, %d negative).",
		posCount+neuCount+negCount, len(themes), posCount, neuCount, negCount)

	return ThemeAnalysisOutput{
		Themes: themes,
		SentimentSummary: SentimentSummary{
			Overall:          overall,
			Summary:          summary,
			PositiveMentions: posCount,
			NeutralMentions:  neuCount,
			NegativeMentions: negCount,
		},
		Evidence: evidence,
	}, nil
}

func sentimentFromCategory(cat NPSCategory) string {
	switch cat {
	case CategoryPromoter:
		return "positive"
	case CategoryDetractor:
		return "negative"
	default:
		return "neutral"
	}
}

func aggregateSentiment(pos, neu, neg int) string {
	switch {
	case pos > 0 && neg > 0:
		return "mixed"
	case pos > 0 && neg == 0 && pos >= neu:
		return "positive"
	case neg > 0 && pos == 0 && neg >= neu:
		return "negative"
	default:
		return "neutral"
	}
}

func matchesAnyKeyword(lowerText string, keywords []string) bool {
	for _, kw := range keywords {
		if strings.Contains(lowerText, kw) {
			return true
		}
	}
	return false
}
