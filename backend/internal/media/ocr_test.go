package media

import (
	"math"
	"slices"
	"testing"
)

func TestSurveyConfidence(t *testing.T) {
	tsv := "bad line\n" +
		"5\t1\t1\t1\t1\t1\t0\t0\t1\t1\t95\twater\n" +
		"5\t1\t1\t1\t1\t2\t0\t0\t1\t1\t60\tneeded\n" +
		"5\t1\t1\t1\t2\t1\t0\t0\t1\t1\t40\tपाणी\n" +
		"5\t1\t1\t1\t2\t2\t0\t0\t1\t1\t-1\tignored\n"
	result := parseTesseractTSV(tsv, 0.7)
	if result.Text != "water needed\nपाणी" || math.Abs(result.AverageConfidence-0.65) > 1e-8 || !slices.Equal(result.LowConfidenceWords, []string{"पाणी", "needed"}) {
		t.Fatalf("unexpected extraction %+v", result)
	}
	if !slices.Contains(result.LanguagesDetected, "English") || !slices.Contains(result.LanguagesDetected, "Marathi") {
		t.Fatal(result.LanguagesDetected)
	}
	extractor := Extractor{threshold: 0.6}
	if !extractor.NeedsReview(result) {
		t.Fatal("uncertain words must trigger review")
	}
	result.LowConfidenceWords = nil
	if extractor.NeedsReview(result) {
		t.Fatal("clean page sent to review")
	}
}
