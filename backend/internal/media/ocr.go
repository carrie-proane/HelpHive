// Package media extracts text from survey images and field audio.
package media

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

var (
	ErrNoText              = errors.New("no readable text was extracted")
	ErrProviderUnavailable = errors.New("media extraction service unavailable")
	ErrGeminiRequired      = errors.New("GEMINI_API_KEY is required for audio transcription")
)

const MaxFileSize = 20 << 20
const MaxSurveyFiles = 10

type Upload struct {
	ID       string
	Filename string
	Path     string
	MIMEType string
	Size     int64
}

func (u Upload) URL() string { return "/api/report-media/" + u.ID }

type Signals struct {
	Type           string   `json:"type"`
	Severity       string   `json:"severity"`
	LocationName   string   `json:"locationName"`
	Title          string   `json:"title"`
	RequiredSkills []string `json:"requiredSkills"`
	Evidence       []string `json:"evidence"`
	Languages      []string `json:"languages"`
	PeopleMention  *int     `json:"peopleMention"`
}

type Engine struct {
	Provider   string  `json:"provider"`
	Model      string  `json:"model"`
	Confidence float64 `json:"confidence"`
}

type Extraction struct {
	Text                 string   `json:"text"`
	RawText              string   `json:"rawText"`
	RoutingText          string   `json:"-"`
	CleanedContent       string   `json:"cleanedContent"`
	FormattedContent     string   `json:"formattedContent"`
	HasTable             bool     `json:"hasTable"`
	AverageConfidence    float64  `json:"averageConfidence"`
	Provider             string   `json:"provider"`
	Model                string   `json:"model"`
	LanguagesDetected    []string `json:"languagesDetected"`
	LowConfidenceWords   []string `json:"lowConfidenceWords"`
	KeyPhrases           []string `json:"keyPhrases"`
	StructuredExtraction Signals  `json:"structuredExtraction"`
	Engines              []Engine `json:"engines"`
}

type SurveyPage struct {
	Filename        string      `json:"filename"`
	ImageURL        string      `json:"imageUrl"`
	ImageURLs       []string    `json:"imageUrls"`
	OCR             *Extraction `json:"ocr,omitempty"`
	CapturedClearly bool        `json:"capturedClearly"`
	Error           string      `json:"error,omitempty"`
}

type Extractor struct {
	threshold     float64
	wordThreshold float64
	languages     string
	tesseract     string
	gemini        *geminiClient
	slots         chan struct{}
}

func NewExtractor() (*Extractor, error) {
	threshold, err := confidenceSetting("OCR_CONFIDENCE_THRESHOLD", .8)
	if err != nil {
		return nil, err
	}
	wordThreshold, err := confidenceSetting("OCR_LOW_CONFIDENCE_WORD_THRESHOLD", .72)
	if err != nil {
		return nil, err
	}
	gemini, err := newGeminiClient()
	if err != nil {
		return nil, err
	}
	languages := cmp.Or(strings.TrimSpace(os.Getenv("OCR_LANGUAGES")), "eng+hin+mar")
	for _, language := range strings.Split(languages, "+") {
		if language == "" || strings.ContainsFunc(language, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
		}) {
			return nil, errors.New("OCR_LANGUAGES must contain Tesseract language codes")
		}
	}
	return &Extractor{
		threshold: threshold, wordThreshold: wordThreshold, languages: languages,
		tesseract: cmp.Or(os.Getenv("TESSERACT_BIN"), "tesseract"), gemini: gemini,
		slots: make(chan struct{}, 2),
	}, nil
}

func confidenceSetting(name string, fallback float64) (float64, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || values.ClampConfidence(value, -1) != value {
		return 0, fmt.Errorf("%s must be between 0 and 1", name)
	}
	return value, nil
}

func (e *Extractor) NeedsReview(extraction Extraction) bool {
	return extraction.AverageConfidence < e.threshold || len(extraction.LowConfidenceWords) > 0
}

func (e *Extractor) acquire(ctx context.Context) error {
	select {
	case e.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *Extractor) Survey(ctx context.Context, upload Upload) (Extraction, error) {
	if err := e.acquire(ctx); err != nil {
		return Extraction{}, err
	}
	defer func() { <-e.slots }()
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()

	type attempt struct {
		result Extraction
		err    error
	}
	ocrResult := make(chan attempt, 1)
	go func() {
		result, err := e.runTesseract(ctx, upload)
		ocrResult <- attempt{result, err}
	}()
	var cloud Extraction
	var cloudErr error
	if e.gemini != nil && geminiImageMIME(upload.MIMEType) {
		cloud, cloudErr = e.gemini.extract(ctx, upload, false)
	}
	local := <-ocrResult
	var result Extraction
	switch {
	case local.err == nil && cloud.Text != "":
		result, cloud = chooseExtraction(local.result, cloud)
		if result.AverageConfidence < e.threshold || cloud.AverageConfidence >= result.AverageConfidence {
			result.LowConfidenceWords = values.UniqueValues(append(result.LowConfidenceWords, cloud.LowConfidenceWords...)...)
		}
		result.Engines = append(result.Engines, cloud.Engines...)
		result.LanguagesDetected = values.UniqueValues(append(result.LanguagesDetected, cloud.LanguagesDetected...)...)
		// Retain the structured signals from the cloud engine when local text wins.
		result.StructuredExtraction = mergeSignals(result.StructuredExtraction, cloud.StructuredExtraction)
		result.KeyPhrases = values.UniqueValues(append(result.KeyPhrases, cloud.KeyPhrases...)...)
		result.Provider += " + " + cloud.Provider
	case local.err == nil:
		result = local.result
	case cloud.Text != "":
		result = cloud
	default:
		if errors.Is(local.err, ErrProviderUnavailable) && !errors.Is(cloudErr, ErrNoText) {
			return Extraction{}, ErrProviderUnavailable
		}
		return Extraction{}, ErrNoText
	}
	return result, nil
}

func (e *Extractor) Transcribe(ctx context.Context, upload Upload) (Extraction, error) {
	if e.gemini == nil {
		return Extraction{}, ErrGeminiRequired
	}
	if err := e.acquire(ctx); err != nil {
		return Extraction{}, err
	}
	defer func() { <-e.slots }()
	ctx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	return e.gemini.extract(ctx, upload, true)
}

func chooseExtraction(a, b Extraction) (Extraction, Extraction) {
	score := func(item Extraction) float64 {
		return item.AverageConfidence*100 + float64(min(len(item.Text), 200))*.03
	}
	if score(b) > score(a) {
		return b, a
	}
	return a, b
}

func (e *Extractor) runTesseract(ctx context.Context, upload Upload) (Extraction, error) {
	binary, err := exec.LookPath(e.tesseract)
	if err != nil {
		return Extraction{}, ErrProviderUnavailable
	}
	if upload.MIMEType == "image/heic" || upload.MIMEType == "image/heif" {
		return Extraction{}, ErrProviderUnavailable
	}
	var best Extraction
	executed := false
	for _, profile := range []string{"3", "6", "11"} {
		if ctx.Err() != nil {
			break
		}
		attempt, cancel := context.WithTimeout(ctx, 20*time.Second)
		output, err := exec.CommandContext(attempt, binary, upload.Path, "stdout", "-l", e.languages, "--psm", profile, "tsv").Output()
		cancel()
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				detail := strings.ToLower(string(exitErr.Stderr))
				if !strings.Contains(detail, "failed loading language") &&
					!strings.Contains(detail, "error opening data file") &&
					!strings.Contains(detail, "couldn't load any languages") {
					executed = true
				}
			}
			continue
		}
		executed = true
		result := parseTesseractTSV(string(output), e.wordThreshold)
		if result.Text == "" {
			continue
		}
		result.Provider = "Tesseract"
		result.Model = "tesseract:" + e.languages + "/psm-" + profile
		result.Engines = []Engine{{result.Provider, result.Model, result.AverageConfidence}}
		if best.Text == "" {
			best = result
		} else {
			best, _ = chooseExtraction(best, result)
		}
		if !e.NeedsReview(best) {
			break
		}
	}
	if best.Text != "" {
		return best, nil
	}
	if !executed {
		return Extraction{}, ErrProviderUnavailable
	}
	return Extraction{}, ErrNoText
}

func parseTesseractTSV(tsv string, lowThreshold float64) Extraction {
	type uncertain struct {
		word       string
		confidence float64
	}
	var flagged []uncertain
	var text strings.Builder
	var total float64
	var count int
	var previousLine string
	scanner := bufio.NewScanner(strings.NewReader(tsv))
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		fields := strings.SplitN(scanner.Text(), "\t", 12)
		if len(fields) != 12 || fields[0] != "5" {
			continue
		}
		word := strings.TrimSpace(fields[11])
		confidence, err := strconv.ParseFloat(fields[10], 64)
		if err != nil || confidence < 0 || word == "" {
			continue
		}
		confidence = values.ClampConfidence(confidence/100, 0)
		line := strings.Join(fields[1:5], "/")
		if count > 0 {
			if line != previousLine {
				text.WriteByte('\n')
			} else {
				text.WriteByte(' ')
			}
		}
		text.WriteString(word)
		previousLine = line
		count++
		total += confidence
		if confidence < lowThreshold {
			flagged = append(flagged, uncertain{word, confidence})
		}
	}
	result := newExtraction(strings.TrimSpace(text.String()))
	if count == 0 {
		return result
	}
	result.AverageConfidence = total / float64(count)
	slices.SortStableFunc(flagged, func(a, b uncertain) int { return cmp.Compare(a.confidence, b.confidence) })
	for _, item := range flagged[:min(12, len(flagged))] {
		result.LowConfidenceWords = append(result.LowConfidenceWords, item.word)
	}
	result.LowConfidenceWords = values.UniqueValues(result.LowConfidenceWords...)
	return result
}

func newExtraction(text string) Extraction {
	languages := detectLanguages(text)
	evidence := task.EvidenceKeywords(text, task.InferNeedType(text))
	return Extraction{
		Text: text, RawText: text, RoutingText: text, CleanedContent: text, FormattedContent: text,
		HasTable:          strings.Contains(text, "|") && strings.Count(text, "|") >= 2,
		LanguagesDetected: languages, LowConfidenceWords: []string{}, KeyPhrases: evidence,
		StructuredExtraction: Signals{Languages: languages, Evidence: evidence},
		Engines:              []Engine{},
	}
}

func detectLanguages(text string) []string {
	hints := []struct {
		start, end rune
		name       string
	}{
		{0x0900, 0x097f, "Marathi"}, {0x0900, 0x097f, "Hindi"},
		{0x0b80, 0x0bff, "Tamil"}, {0x0c00, 0x0c7f, "Telugu"},
		{0x0c80, 0x0cff, "Kannada"}, {0x0600, 0x06ff, "Urdu"},
	}
	languages := []string{}
	for _, hint := range hints {
		if strings.ContainsFunc(text, func(r rune) bool { return r >= hint.start && r <= hint.end }) {
			languages = append(languages, hint.name)
		}
	}
	if strings.ContainsFunc(text, func(r rune) bool { return r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' }) {
		languages = append(languages, "English")
	}
	return languages
}

func mergeSignals(primary, secondary Signals) Signals {
	primary.Type = cmp.Or(primary.Type, secondary.Type)
	primary.Severity = cmp.Or(primary.Severity, secondary.Severity)
	primary.LocationName = cmp.Or(primary.LocationName, secondary.LocationName)
	primary.Title = cmp.Or(primary.Title, secondary.Title)
	primary.RequiredSkills = values.UniqueValues(append(primary.RequiredSkills, secondary.RequiredSkills...)...)
	primary.Evidence = values.UniqueValues(append(primary.Evidence, secondary.Evidence...)...)
	primary.Languages = values.UniqueValues(append(primary.Languages, secondary.Languages...)...)
	if primary.PeopleMention == nil {
		primary.PeopleMention = secondary.PeopleMention
	}
	return primary
}

// MergeSurvey preserves every successful page in upload order, avoiding
// invented or dropped content during summarization.
func MergeSurvey(pages []SurveyPage) Extraction {
	merged := newExtraction("")
	var text, raw, routing []string
	var count int
	for index, page := range pages {
		if page.OCR == nil {
			continue
		}
		item := *page.OCR
		label := fmt.Sprintf("Page %d (%s)\n", index+1, page.Filename)
		text = append(text, label+item.FormattedContent)
		raw = append(raw, label+item.RawText)
		routing = append(routing, cmp.Or(item.RoutingText, item.RawText, item.Text))
		count++
		merged.AverageConfidence += item.AverageConfidence
		merged.LanguagesDetected = append(merged.LanguagesDetected, item.LanguagesDetected...)
		merged.LowConfidenceWords = append(merged.LowConfidenceWords, item.LowConfidenceWords...)
		merged.KeyPhrases = append(merged.KeyPhrases, item.KeyPhrases...)
		merged.Engines = append(merged.Engines, item.Engines...)
		merged.StructuredExtraction = mergeSignals(merged.StructuredExtraction, item.StructuredExtraction)
		merged.HasTable = merged.HasTable || item.HasTable
	}
	if count == 0 {
		return merged
	}
	merged.Text = strings.Join(text, "\n\n---\n\n")
	merged.RawText = strings.Join(raw, "\n\n---\n\n")
	merged.RoutingText = strings.Join(routing, "\n\n")
	merged.CleanedContent, merged.FormattedContent = merged.Text, merged.Text
	merged.AverageConfidence /= float64(count)
	merged.LanguagesDetected = values.UniqueValues(merged.LanguagesDetected...)
	merged.LowConfidenceWords = values.UniqueValues(merged.LowConfidenceWords...)
	merged.KeyPhrases = values.UniqueValues(merged.KeyPhrases...)
	merged.Provider = "OCR batch merge"
	return merged
}
