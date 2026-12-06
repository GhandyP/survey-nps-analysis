package main

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"strings"
	"testing"

	"google.golang.org/adk/model"
	"google.golang.org/genai"
)

// fakeLLM implements model.LLM for deterministic offline ADK runner tests.
type fakeLLM struct {
	name      string
	responses []string
	err       error
	calls     int
	lastReq   *model.LLMRequest
}

func (f *fakeLLM) Name() string {
	if f.name != "" {
		return f.name
	}
	return "fake-gemini"
}

func (f *fakeLLM) GenerateContent(_ context.Context, req *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	f.calls++
	f.lastReq = req
	return func(yield func(*model.LLMResponse, error) bool) {
		if f.err != nil {
			yield(nil, f.err)
			return
		}
		idx := f.calls - 1
		if idx >= len(f.responses) {
			idx = len(f.responses) - 1
		}
		text := ""
		if idx >= 0 && len(f.responses) > 0 {
			text = f.responses[idx]
		}
		resp := &model.LLMResponse{
			Content:      genai.NewContentFromText(text, genai.RoleModel),
			TurnComplete: true,
		}
		yield(resp, nil)
	}
}

func TestLoadADKConfigFromEnv(t *testing.T) {
	tests := []struct {
		name      string
		apiKey    string
		modelName string
		wantKey   string
		wantModel string
	}{
		{
			name:      "default model when ADK_MODEL is unset",
			apiKey:    "test-api-key",
			modelName: "",
			wantKey:   "test-api-key",
			wantModel: DefaultADKModel,
		},
		{
			name:      "override model via ADK_MODEL",
			apiKey:    "  secret-key  ",
			modelName: "  gemini-2.5-flash  ",
			wantKey:   "secret-key",
			wantModel: "gemini-2.5-flash",
		},
		{
			name:      "empty environment falls back to default model",
			apiKey:    "",
			modelName: "",
			wantKey:   "",
			wantModel: DefaultADKModel,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GOOGLE_API_KEY", tt.apiKey)
			t.Setenv("ADK_MODEL", tt.modelName)

			got := LoadADKConfigFromEnv()
			if got.APIKey != tt.wantKey {
				t.Errorf("APIKey = %q, want %q", got.APIKey, tt.wantKey)
			}
			if got.ModelName != tt.wantModel {
				t.Errorf("ModelName = %q, want %q", got.ModelName, tt.wantModel)
			}
			if got.AppName == "" {
				t.Errorf("AppName should be populated with a non-empty default")
			}
		})
	}
}

func TestNewADKThemeAnalyzer_Validation(t *testing.T) {
	tests := []struct {
		name    string
		cfg     ADKConfig
		wantErr string
	}{
		{
			name:    "missing API key returns error",
			cfg:     ADKConfig{APIKey: ""},
			wantErr: "GOOGLE_API_KEY",
		},
		{
			name:    "whitespace API key returns error",
			cfg:     ADKConfig{APIKey: "   "},
			wantErr: "GOOGLE_API_KEY",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			analyzer, err := NewADKThemeAnalyzer(context.Background(), tt.cfg)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantErr)
			}
			if analyzer != nil {
				t.Errorf("expected nil analyzer on error, got %+v", analyzer)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q, want substring %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestNewADKThemeAnalyzerWithModel_NilModel(t *testing.T) {
	analyzer, err := NewADKThemeAnalyzerWithModel(nil, ADKConfig{})
	if err == nil {
		t.Fatal("expected error for nil model, got nil")
	}
	if analyzer != nil {
		t.Errorf("expected nil analyzer on error, got %+v", analyzer)
	}
}

func TestThemeAnalysisOutputSchema(t *testing.T) {
	schema := ThemeAnalysisOutputSchema()
	if schema == nil {
		t.Fatal("ThemeAnalysisOutputSchema() returned nil")
	}
	if schema.Type != genai.TypeObject {
		t.Errorf("root Type = %q, want %q", schema.Type, genai.TypeObject)
	}
	for _, field := range []string{"themes", "sentimentSummary", "evidence"} {
		if _, ok := schema.Properties[field]; !ok {
			t.Errorf("schema missing required property %q", field)
		}
	}
	if schema.Properties["themes"].Type != genai.TypeArray {
		t.Errorf("themes Type = %q, want %q", schema.Properties["themes"].Type, genai.TypeArray)
	}
	if schema.Properties["sentimentSummary"].Type != genai.TypeObject {
		t.Errorf("sentimentSummary Type = %q, want %q", schema.Properties["sentimentSummary"].Type, genai.TypeObject)
	}
	if schema.Properties["evidence"].Type != genai.TypeArray {
		t.Errorf("evidence Type = %q, want %q", schema.Properties["evidence"].Type, genai.TypeArray)
	}
}

func TestParseThemeAnalysisJSON(t *testing.T) {
	validPayload := `{
		"themes": [
			{
				"name": "Onboarding",
				"summary": "Users praised the quick initial setup.",
				"sentiment": "positive",
				"mentionCount": 1,
				"anonymousIDs": ["anon-001"]
			}
		],
		"sentimentSummary": {
			"overall": "positive",
			"summary": "Mostly positive onboarding feedback.",
			"positiveMentions": 1,
			"neutralMentions": 0,
			"negativeMentions": 0
		},
		"evidence": [
			{
				"anonymousID": "anon-001",
				"quote": "Onboarding was super smooth",
				"theme": "Onboarding",
				"sentiment": "positive",
				"language": "en"
			}
		]
	}`

	tests := []struct {
		name       string
		raw        string
		wantErr    bool
		wantThemes int
		wantEvid   int
	}{
		{
			name:       "clean JSON",
			raw:        validPayload,
			wantErr:    false,
			wantThemes: 1,
			wantEvid:   1,
		},
		{
			name:       "markdown json code fence",
			raw:        "```json\n" + validPayload + "\n```",
			wantErr:    false,
			wantThemes: 1,
			wantEvid:   1,
		},
		{
			name:       "plain markdown code fence with surrounding whitespace",
			raw:        "\n  ```\n" + validPayload + "\n```  \n",
			wantErr:    false,
			wantThemes: 1,
			wantEvid:   1,
		},
		{
			name:    "empty string returns error",
			raw:     "   ",
			wantErr: true,
		},
		{
			name:    "malformed JSON returns error",
			raw:     `{"themes": [`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseThemeAnalysisJSON(tt.raw)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (output=%+v)", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got.Themes) != tt.wantThemes {
				t.Errorf("len(Themes) = %d, want %d", len(got.Themes), tt.wantThemes)
			}
			if len(got.Evidence) != tt.wantEvid {
				t.Errorf("len(Evidence) = %d, want %d", len(got.Evidence), tt.wantEvid)
			}
			if got.SentimentSummary.Overall != "positive" {
				t.Errorf("SentimentSummary.Overall = %q, want %q", got.SentimentSummary.Overall, "positive")
			}
		})
	}
}

func TestADKThemeAnalyzer_AnalyzeThemes(t *testing.T) {
	expectedOut := ThemeAnalysisOutput{
		Themes: []Theme{
			{
				Name:         "Onboarding",
				Summary:      "Smooth onboarding flow across English and Spanish users.",
				Sentiment:    "positive",
				MentionCount: 2,
				AnonymousIDs: []string{"anon-1", "anon-2"},
			},
			{
				Name:         "Pricing",
				Summary:      "Users raised concerns about pricing tiers.",
				Sentiment:    "negative",
				MentionCount: 1,
				AnonymousIDs: []string{"anon-2"},
			},
		},
		SentimentSummary: SentimentSummary{
			Overall:          "mixed",
			Summary:          "Positive onboarding balanced by pricing concerns.",
			PositiveMentions: 1,
			NeutralMentions:  0,
			NegativeMentions: 1,
		},
		Evidence: []Evidence{
			{
				AnonymousID: "anon-1",
				Quote:       "Onboarding was fast and clear.",
				Theme:       "Onboarding",
				Sentiment:   "positive",
				Language:    "en",
			},
			{
				AnonymousID: "anon-2",
				Quote:       "El registro fue simple pero el precio es muy caro.",
				Theme:       "Pricing",
				Sentiment:   "negative",
				Language:    "es",
			},
		},
	}
	encodedExpected, err := json.Marshal(expectedOut)
	if err != nil {
		t.Fatalf("marshal expected output: %v", err)
	}

	sampleReq := ThemeAnalysisRequest{
		BatchID:        "q4-2026",
		TargetLanguage: "en",
		Responses: []ThemeInputResponse{
			{
				AnonymousID: "anon-1",
				Category:    CategoryPromoter,
				Text:        "Onboarding was fast and clear.",
				Language:    "en",
			},
			{
				AnonymousID: "anon-2",
				Category:    CategoryDetractor,
				Text:        "El registro fue simple pero el precio es muy caro.",
				Language:    "es",
			},
		},
	}

	tests := []struct {
		name      string
		req       ThemeAnalysisRequest
		llmResp   string
		llmErr    error
		wantErr   bool
		wantCalls int
	}{
		{
			name:      "executes ADK runner session and parses structured JSON",
			req:       sampleReq,
			llmResp:   string(encodedExpected),
			wantErr:   false,
			wantCalls: 1,
		},
		{
			name: "fallback session ID when BatchID is empty",
			req: ThemeAnalysisRequest{
				BatchID:        "",
				TargetLanguage: "en",
				Responses:      sampleReq.Responses,
			},
			llmResp:   "```json\n" + string(encodedExpected) + "\n```",
			wantErr:   false,
			wantCalls: 1,
		},
		{
			name: "empty responses returns empty output without invoking LLM",
			req: ThemeAnalysisRequest{
				BatchID:        "empty-batch",
				TargetLanguage: "en",
				Responses:      nil,
			},
			llmResp:   string(encodedExpected),
			wantErr:   false,
			wantCalls: 0,
		},
		{
			name:      "propagates model error",
			req:       sampleReq,
			llmErr:    errors.New("upstream model unavailable"),
			wantErr:   true,
			wantCalls: 1,
		},
		{
			name:      "returns error on malformed model output",
			req:       sampleReq,
			llmResp:   "not valid json at all",
			wantErr:   true,
			wantCalls: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeLLM{
				responses: []string{tt.llmResp},
				err:       tt.llmErr,
			}

			analyzer, err := NewADKThemeAnalyzerWithModel(fake, ADKConfig{AppName: "test-survey-app"})
			if err != nil {
				t.Fatalf("NewADKThemeAnalyzerWithModel() error = %v", err)
			}

			// Critical security/architecture invariant: ZERO write tools registered.
			if got := analyzer.ToolCount(); got != 0 {
				t.Fatalf("ToolCount() = %d, want 0 (no write tools allowed)", got)
			}

			// Verify interface satisfaction.
			var _ ThemeAnalyzer = analyzer

			got, err := analyzer.AnalyzeThemes(context.Background(), tt.req)
			if fake.calls != tt.wantCalls {
				t.Errorf("LLM calls = %d, want %d", fake.calls, tt.wantCalls)
			}
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (output=%+v)", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("AnalyzeThemes() unexpected error: %v", err)
			}

			if len(tt.req.Responses) == 0 {
				if len(got.Themes) != 0 || len(got.Evidence) != 0 {
					t.Errorf("expected empty themes/evidence for empty input, got %+v", got)
				}
				return
			}

			if len(got.Themes) != len(expectedOut.Themes) {
				t.Fatalf("len(Themes) = %d, want %d", len(got.Themes), len(expectedOut.Themes))
			}
			if got.Themes[0].Name != "Onboarding" || got.Themes[1].Name != "Pricing" {
				t.Errorf("unexpected theme names: %+v", got.Themes)
			}
			if len(got.Evidence) != len(expectedOut.Evidence) {
				t.Fatalf("len(Evidence) = %d, want %d", len(got.Evidence), len(expectedOut.Evidence))
			}
			if got.SentimentSummary.Overall != "mixed" {
				t.Errorf("SentimentSummary.Overall = %q, want %q", got.SentimentSummary.Overall, "mixed")
			}

			// Verify the serialized request reached the LLM with OutputSchema configured.
			if fake.lastReq == nil {
				t.Fatal("expected fakeLLM to capture LLMRequest")
			}
			if fake.lastReq.Config == nil || fake.lastReq.Config.ResponseSchema == nil {
				t.Errorf("expected LLMRequest.Config.ResponseSchema to be set from OutputSchema")
			}
		})
	}
}

func TestHeuristicThemeAnalyzer_AnalyzeThemes(t *testing.T) {
	tests := []struct {
		name             string
		req              ThemeAnalysisRequest
		wantThemes       map[string][]string // theme name -> expected anonymousIDs
		wantOverall      string
		wantPos          int
		wantNeu          int
		wantNeg          int
		wantMinEvidence  int
	}{
		{
			name: "mixed language and multi-theme overlap",
			req: ThemeAnalysisRequest{
				BatchID:        "mixed-batch",
				TargetLanguage: "en",
				Responses: []ThemeInputResponse{
					{
						AnonymousID: "anon-en-1",
						Category:    CategoryPromoter,
						Text:        "Great onboarding setup and fast support team.",
						Language:    "en",
					},
					{
						AnonymousID: "anon-es-1",
						Category:    CategoryDetractor,
						Text:        "El precio es muy caro y exportar a PDF en móvil falla constantemente.",
						Language:    "es",
					},
					{
						AnonymousID: "anon-en-2",
						Category:    CategoryPassive,
						Text:        "Overall okay experience, nothing major to add.",
						Language:    "en",
					},
				},
			},
			wantThemes: map[string][]string{
				"Onboarding":       {"anon-en-1"},
				"Support":          {"anon-en-1"},
				"Pricing":          {"anon-es-1"},
				"Mobile Export":    {"anon-es-1"},
				"Reliability":      {"anon-es-1"},
				"General Feedback": {"anon-en-2"},
			},
			wantOverall:     "mixed",
			wantPos:         1,
			wantNeu:         1,
			wantNeg:         1,
			wantMinEvidence: 6,
		},
		{
			name: "empty batch returns zeroed summary",
			req: ThemeAnalysisRequest{
				BatchID:        "empty",
				TargetLanguage: "en",
				Responses:      nil,
			},
			wantThemes:      map[string][]string{},
			wantOverall:     "neutral",
			wantPos:         0,
			wantNeu:         0,
			wantNeg:         0,
			wantMinEvidence: 0,
		},
		{
			name: "all positive Spanish responses produce positive overall sentiment",
			req: ThemeAnalysisRequest{
				BatchID:        "es-pos",
				TargetLanguage: "en",
				Responses: []ThemeInputResponse{
					{
						AnonymousID: "anon-es-10",
						Category:    CategoryPromoter,
						Text:        "Excelente soporte y configuración rápida.",
						Language:    "es",
					},
					{
						AnonymousID: "anon-es-11",
						Category:    CategoryPromoter,
						Text:        "La estabilidad del sistema es genial.",
						Language:    "es",
					},
				},
			},
			wantThemes: map[string][]string{
				"Onboarding":  {"anon-es-10"},
				"Support":     {"anon-es-10"},
				"Reliability": {"anon-es-11"},
			},
			wantOverall:     "positive",
			wantPos:         2,
			wantNeu:         0,
			wantNeg:         0,
			wantMinEvidence: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			analyzer := NewHeuristicThemeAnalyzer()
			var _ ThemeAnalyzer = analyzer

			got, err := analyzer.AnalyzeThemes(context.Background(), tt.req)
			if err != nil {
				t.Fatalf("AnalyzeThemes() error = %v", err)
			}

			if got.SentimentSummary.Overall != tt.wantOverall {
				t.Errorf("SentimentSummary.Overall = %q, want %q", got.SentimentSummary.Overall, tt.wantOverall)
			}
			if got.SentimentSummary.PositiveMentions != tt.wantPos {
				t.Errorf("PositiveMentions = %d, want %d", got.SentimentSummary.PositiveMentions, tt.wantPos)
			}
			if got.SentimentSummary.NeutralMentions != tt.wantNeu {
				t.Errorf("NeutralMentions = %d, want %d", got.SentimentSummary.NeutralMentions, tt.wantNeu)
			}
			if got.SentimentSummary.NegativeMentions != tt.wantNeg {
				t.Errorf("NegativeMentions = %d, want %d", got.SentimentSummary.NegativeMentions, tt.wantNeg)
			}

			if len(got.Themes) != len(tt.wantThemes) {
				t.Fatalf("len(Themes) = %d, want %d (got=%+v)", len(got.Themes), len(tt.wantThemes), got.Themes)
			}

			themeByName := make(map[string]Theme, len(got.Themes))
			for _, th := range got.Themes {
				themeByName[th.Name] = th
			}
			for wantName, wantIDs := range tt.wantThemes {
				th, ok := themeByName[wantName]
				if !ok {
					t.Errorf("missing expected theme %q", wantName)
					continue
				}
				if th.MentionCount != len(wantIDs) {
					t.Errorf("theme %q MentionCount = %d, want %d", wantName, th.MentionCount, len(wantIDs))
				}
				if len(th.AnonymousIDs) != len(wantIDs) {
					t.Errorf("theme %q AnonymousIDs = %v, want %v", wantName, th.AnonymousIDs, wantIDs)
					continue
				}
				for i, id := range wantIDs {
					if th.AnonymousIDs[i] != id {
						t.Errorf("theme %q AnonymousIDs[%d] = %q, want %q", wantName, i, th.AnonymousIDs[i], id)
					}
				}
			}

			if len(got.Evidence) < tt.wantMinEvidence {
				t.Errorf("len(Evidence) = %d, want at least %d", len(got.Evidence), tt.wantMinEvidence)
			}

			// Verify every quote is verbatim grounded in its respondent's input text.
			textByID := make(map[string]string, len(tt.req.Responses))
			for _, r := range tt.req.Responses {
				textByID[r.AnonymousID] = r.Text
			}
			for _, ev := range got.Evidence {
				src, ok := textByID[ev.AnonymousID]
				if !ok {
					t.Errorf("evidence references unknown anonymousID %q", ev.AnonymousID)
					continue
				}
				if ev.Quote == "" || !strings.Contains(src, ev.Quote) {
					t.Errorf("evidence quote %q is not verbatim grounded in source %q", ev.Quote, src)
				}
			}
		})
	}
}
