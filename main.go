package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"survey-nps-analysis/adapters"
)

func main() {
	if err := runCLI(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, time.Now().UTC); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func runCLI(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, nowFn func() time.Time) error {
	fs := flag.NewFlagSet("survey-nps-analysis", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		inputPath             string
		format                string
		batchID               string
		salt                  string
		mode                  string
		minGroupSize          int
		duplicatePolicy       string
		scrubPII              bool
		exportFormat          string
		reviewerID            string
		privacyChecked        bool
		interpretationChecked bool
		reviewNotes           string
	)

	fs.StringVar(&inputPath, "input", "", "Path to survey JSON or CSV file (defaults to stdin)")
	fs.StringVar(&format, "format", "auto", "Input format: auto, json, or csv")
	fs.StringVar(&batchID, "batch-id", "", "Optional batch ID override")
	fs.StringVar(&salt, "salt", "", "Optional anonymization salt for hashing raw respondent identifiers")
	fs.StringVar(&mode, "mode", "auto", "Theme analyzer mode: auto (ADK if GOOGLE_API_KEY set, else offline), adk, or offline")
	fs.IntVar(&minGroupSize, "min-group-size", DefaultAnalysisPolicy().MinGroupSize, "Minimum group size for k-anonymity small-sample suppression")
	fs.StringVar(&duplicatePolicy, "duplicate-policy", string(DuplicateKeepFirst), "Duplicate anonymousID handling: keep_first or reject")
	fs.BoolVar(&scrubPII, "scrub-pii", true, "Scrub email addresses and phone numbers before theme analysis")
	fs.StringVar(&exportFormat, "export", "", "Optional review-gated export format: json or markdown")
	fs.StringVar(&reviewerID, "reviewer", "", "Human reviewer ID required when --export is set")
	fs.BoolVar(&privacyChecked, "privacy-checked", false, "Confirm human privacy review passed (required for --export)")
	fs.BoolVar(&interpretationChecked, "interpretation-checked", false, "Confirm human interpretation review passed (required for --export)")
	fs.StringVar(&reviewNotes, "review-notes", "", "Optional human reviewer notes for export audit trail")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	dupPolicy, err := parseDuplicatePolicy(duplicatePolicy)
	if err != nil {
		return err
	}

	resolvedFormat, err := resolveInputFormat(format, inputPath)
	if err != nil {
		return err
	}

	reader := stdin
	if inputPath != "" {
		f, err := os.Open(inputPath)
		if err != nil {
			return fmt.Errorf("open input %q: %w", inputPath, err)
		}
		defer f.Close()
		reader = f
	}

	importOpts := adapters.ImportOptions{
		BatchID: batchID,
		Salt:    salt,
	}

	var batch SurveyBatch
	switch resolvedFormat {
	case "json":
		batch, err = adapters.ImportJSON(reader, importOpts)
	case "csv":
		batch, err = adapters.ImportCSV(reader, importOpts)
	default:
		return fmt.Errorf("unsupported input format %q", resolvedFormat)
	}
	if err != nil {
		return fmt.Errorf("import survey batch: %w", err)
	}

	analyzer, err := selectThemeAnalyzer(ctx, mode)
	if err != nil {
		return err
	}

	policy := AnalysisPolicy{
		MinGroupSize:        minGroupSize,
		DuplicatePolicy:     dupPolicy,
		ScrubPII:            scrubPII,
		TargetThemeLanguage: "en",
	}

	analysis, err := AnalyzeBatch(ctx, batch, policy, analyzer)
	if err != nil {
		return fmt.Errorf("analyze batch: %w", err)
	}

	if exportFormat != "" {
		approval := ReviewApproval{
			ReviewerID:            reviewerID,
			ApprovedAt:            nowFn(),
			PrivacyChecked:        privacyChecked,
			InterpretationChecked: interpretationChecked,
			Notes:                 reviewNotes,
		}
		report, err := adapters.ExportReport(analysis, approval, nowFn())
		if err != nil {
			return fmt.Errorf("export report: %w", err)
		}

		switch strings.ToLower(strings.TrimSpace(exportFormat)) {
		case "json":
			raw, err := adapters.MarshalReportJSON(report)
			if err != nil {
				return fmt.Errorf("marshal report json: %w", err)
			}
			_, err = fmt.Fprintln(stdout, string(raw))
			return err
		case "markdown", "md":
			_, err := io.WriteString(stdout, adapters.FormatMarkdownSummary(report))
			return err
		default:
			return fmt.Errorf("unsupported export format %q (expected json or markdown)", exportFormat)
		}
	}

	raw, err := json.MarshalIndent(analysis, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal analysis json: %w", err)
	}
	_, err = fmt.Fprintln(stdout, string(raw))
	return err
}

func parseDuplicatePolicy(raw string) (DuplicatePolicy, error) {
	switch DuplicatePolicy(strings.ToLower(strings.TrimSpace(raw))) {
	case DuplicateKeepFirst:
		return DuplicateKeepFirst, nil
	case DuplicateReject:
		return DuplicateReject, nil
	default:
		return "", fmt.Errorf("invalid --duplicate-policy %q (expected keep_first or reject)", raw)
	}
}

func resolveInputFormat(format, inputPath string) (string, error) {
	norm := strings.ToLower(strings.TrimSpace(format))
	switch norm {
	case "json", "csv":
		return norm, nil
	case "", "auto":
		if strings.EqualFold(filepath.Ext(inputPath), ".csv") {
			return "csv", nil
		}
		return "json", nil
	default:
		return "", fmt.Errorf("invalid --format %q (expected auto, json, or csv)", format)
	}
}

func selectThemeAnalyzer(ctx context.Context, mode string) (ThemeAnalyzer, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "offline":
		return NewHeuristicThemeAnalyzer(), nil
	case "adk":
		cfg := LoadADKConfigFromEnv()
		return NewADKThemeAnalyzer(ctx, cfg)
	case "", "auto":
		cfg := LoadADKConfigFromEnv()
		if cfg.APIKey != "" {
			return NewADKThemeAnalyzer(ctx, cfg)
		}
		return NewHeuristicThemeAnalyzer(), nil
	default:
		return nil, fmt.Errorf("invalid --mode %q (expected auto, adk, or offline)", mode)
	}
}
