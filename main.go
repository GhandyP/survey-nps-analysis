package main

import (
	"context"
	"log"
	"os"

	"github.com/GhandyP/adk-go-enterprise-cookbook/internal/adkhelper"
)

func main() {
	if err := adkhelper.Run(
		context.Background(),
		os.Args[1:],
		"case_52_survey_nps_analysis",
		"A text-only starting point for survey and nps analysis.",
		"Analyze survey responses supplied by the user. Group themes, summarize sentiment, and keep representative quotes linked to the supplied anonymous IDs.",
	); err != nil {
		log.Fatal(err)
	}
}
