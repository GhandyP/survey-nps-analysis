package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"survey-nps-analysis/adapters"
)

func fixedClock() time.Time {
	return time.Date(2026, 12, 5, 19, 30, 0, 0, time.UTC)
}

func TestEndToEndFixturePipeline(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := []string{
		"--input", "testdata/responses.json",
		"--mode", "offline",
		"--min-group-size", "5",
	}

	if err := runCLI(context.Background(), args, strings.NewReader(""), &stdout, &stderr, fixedClock); err != nil {
		t.Fatalf("runCLI() unexpected error: %v (stderr: %s)", err, stderr.String())
	}

	var got SurveyAnalysis
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("failed to parse CLI JSON output: %v\noutput:\n%s", err, stdout.String())
	}

	// Verify official deterministic NPS and exact reconciliation on testdata/responses.json.
	if err := got.Counts.Reconcile(); err != nil {
		t.Fatalf("Counts.Reconcile() failed: %v", err)
	}
	if got.Counts.TotalReceived != 14 {
		t.Fatalf("TotalReceived = %d, want 14", got.Counts.TotalReceived)
	}
	if got.Counts.ValidResponses != 12 {
		t.Fatalf("ValidResponses = %d, want 12", got.Counts.ValidResponses)
	}
	if got.Counts.DuplicatesSkipped != 1 {
		t.Fatalf("DuplicatesSkipped = %d, want 1", got.Counts.DuplicatesSkipped)
	}
	if got.Counts.InvalidResponses != 1 {
		t.Fatalf("InvalidResponses = %d, want 1", got.Counts.InvalidResponses)
	}
	if got.Counts.Promoters != 5 || got.Counts.Passives != 3 || got.Counts.Detractors != 4 {
		t.Fatalf("NPS buckets = (%d, %d, %d), want (5, 3, 4)",
			got.Counts.Promoters, got.Counts.Passives, got.Counts.Detractors)
	}
	if got.Counts.BlankTextResponses != 1 || got.Counts.AnalyzedTextResponses != 11 {
		t.Fatalf("text split = (blank=%d, analyzed=%d), want (1, 11)",
			got.Counts.BlankTextResponses, got.Counts.AnalyzedTextResponses)
	}
	if got.NPS.Suppressed {
		t.Fatalf("expected cohort NPS not to be suppressed for 12 valid responses")
	}
	if got.NPS.Score != 8 {
		t.Fatalf("NPS.Score = %d, want 8", got.NPS.Score)
	}
	if got.Counts.PIIRedactions < 2 {
		t.Fatalf("PIIRedactions = %d, want >= 2 (email + phone in resp-009)", got.Counts.PIIRedactions)
	}
	if !got.RequiresHumanReview {
		t.Fatalf("RequiresHumanReview = false, want true")
	}

	// Verify no raw PII leaked into output JSON.
	rawOut := stdout.String()
	if strings.Contains(rawOut, "user@example.com") || strings.Contains(rawOut, "+1-555-0199") {
		t.Fatalf("raw PII leaked into analysis output:\n%s", rawOut)
	}

	// Verify small-sample theme suppression (Mobile Export has only 2 mentions < 5).
	foundMobile := false
	for _, th := range got.Themes {
		if th.Name == "Mobile Export" {
			foundMobile = true
			if !th.Suppressed {
				t.Fatalf("expected Mobile Export theme to be suppressed")
			}
			if len(th.AnonymousIDs) != 0 || th.MentionCount != 0 {
				t.Fatalf("suppressed Mobile Export leaked IDs/count: %+v", th)
			}
		}
	}
	if !foundMobile {
		t.Fatalf("expected Mobile Export theme to be present as suppressed entry")
	}
	for _, ev := range got.Evidence {
		if ev.Theme == "Mobile Export" {
			t.Fatalf("suppressed theme Mobile Export leaked evidence: %+v", ev)
		}
	}
}

func TestEndToEndReviewGatedExport(t *testing.T) {
	t.Run("export denied without human review approval", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		args := []string{
			"--input", "testdata/responses.json",
			"--mode", "offline",
			"--export", "json",
			"--reviewer", "rev-01",
			"--privacy-checked=true",
			"--interpretation-checked=false",
		}
		err := runCLI(context.Background(), args, strings.NewReader(""), &stdout, &stderr, fixedClock)
		if !errors.Is(err, ErrReviewRequired) {
			t.Fatalf("runCLI() error = %v, want %v", err, ErrReviewRequired)
		}
	})

	t.Run("export json succeeds with full human review approval", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		args := []string{
			"--input", "testdata/responses.json",
			"--mode", "offline",
			"--export", "json",
			"--reviewer", "rev-privacy-42",
			"--privacy-checked=true",
			"--interpretation-checked=true",
			"--review-notes", "Privacy and interpretation verified.",
		}
		if err := runCLI(context.Background(), args, strings.NewReader(""), &stdout, &stderr, fixedClock); err != nil {
			t.Fatalf("runCLI() unexpected error: %v", err)
		}

		var report adapters.DashboardReport
		if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
			t.Fatalf("failed to decode DashboardReport: %v", err)
		}
		if !report.ReadOnly {
			t.Fatalf("report.ReadOnly = false, want true")
		}
		if report.Approval.ReviewerID != "rev-privacy-42" {
			t.Fatalf("ReviewerID = %q, want rev-privacy-42", report.Approval.ReviewerID)
		}
		if report.Analysis.NPS.Score != 8 {
			t.Fatalf("Analysis.NPS.Score = %d, want 8", report.Analysis.NPS.Score)
		}
	})

	t.Run("export markdown succeeds with full human review approval", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		args := []string{
			"--input", "testdata/responses.json",
			"--mode", "offline",
			"--export", "markdown",
			"--reviewer", "rev-privacy-42",
			"--privacy-checked=true",
			"--interpretation-checked=true",
		}
		if err := runCLI(context.Background(), args, strings.NewReader(""), &stdout, &stderr, fixedClock); err != nil {
			t.Fatalf("runCLI() unexpected error: %v", err)
		}
		md := stdout.String()
		if !strings.Contains(md, "rev-privacy-42") {
			t.Fatalf("markdown report missing reviewer ID:\n%s", md)
		}
		if strings.Contains(md, "user@example.com") {
			t.Fatalf("markdown report leaked raw email PII:\n%s", md)
		}
	})
}

func TestEndToEndCSVImportAndAnonymization(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "survey.csv")
	csvData := strings.Join([]string{
		"email,name,nps_score,feedback",
		"alice@corp.example,Alice Smith,10,Fast onboarding and helpful support.",
		"bob@corp.example,Bob Jones,9,Great onboarding documentation.",
		"carol@corp.example,Carol Lee,9,El onboarding fue rapido y claro.",
		"dave@corp.example,Dave Kim,8,Pricing is fair and onboarding worked.",
		"erin@corp.example,Erin Park,6,Support was slow and pricing is confusing.",
	}, "\n")
	if err := os.WriteFile(csvPath, []byte(csvData), 0o600); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	var stdout, stderr bytes.Buffer
	args := []string{
		"--input", csvPath,
		"--salt", "unit-test-salt",
		"--mode", "offline",
		"--min-group-size", "3",
	}
	if err := runCLI(context.Background(), args, strings.NewReader(""), &stdout, &stderr, fixedClock); err != nil {
		t.Fatalf("runCLI() unexpected error: %v", err)
	}

	raw := stdout.String()
	for _, forbidden := range []string{"alice@corp.example", "Alice Smith", "bob@corp.example", "Bob Jones"} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("CSV PII %q leaked into output:\n%s", forbidden, raw)
		}
	}

	var got SurveyAnalysis
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("Unmarshal() error: %v", err)
	}
	if err := got.Counts.Reconcile(); err != nil {
		t.Fatalf("Counts.Reconcile() error: %v", err)
	}
	if got.Counts.ValidResponses != 5 || got.Counts.Promoters != 3 || got.Counts.Passives != 1 || got.Counts.Detractors != 1 {
		t.Fatalf("unexpected CSV counts: %+v", got.Counts)
	}
	// NPS = (3 - 1) / 5 * 100 = 40
	if got.NPS.Score != 40 {
		t.Fatalf("NPS.Score = %d, want 40", got.NPS.Score)
	}
}

func TestRunCLIErrorCases(t *testing.T) {
	t.Setenv("GOOGLE_API_KEY", "")

	tests := []struct {
		name string
		args []string
	}{
		{
			name: "missing input file",
			args: []string{"--input", filepath.Join(t.TempDir(), "does-not-exist.json"), "--mode", "offline"},
		},
		{
			name: "invalid duplicate policy",
			args: []string{"--input", "testdata/responses.json", "--duplicate-policy", "invalid"},
		},
		{
			name: "invalid format",
			args: []string{"--input", "testdata/responses.json", "--format", "xml"},
		},
		{
			name: "adk mode without api key",
			args: []string{"--input", "testdata/responses.json", "--mode", "adk"},
		},
		{
			name: "duplicate reject fails on fixture with duplicate ID",
			args: []string{"--input", "testdata/responses.json", "--mode", "offline", "--duplicate-policy", "reject"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := runCLI(context.Background(), tt.args, strings.NewReader(""), &stdout, &stderr, fixedClock)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tt.name)
			}
		})
	}
}
