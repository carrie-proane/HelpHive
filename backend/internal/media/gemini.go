package media

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

const geminiBaseURL = "https://generativelanguage.googleapis.com"

type geminiClient struct {
	base       *url.URL
	key        string
	imageModel string
	audioModel string
	http       *http.Client
}

func newGeminiClient() (*geminiClient, error) {
	key := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	if key == "" {
		return nil, nil
	}
	base, err := url.Parse(cmp.Or(strings.TrimSpace(os.Getenv("GEMINI_API_BASE_URL")), geminiBaseURL))
	if err != nil || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" ||
		(base.Scheme != "https" && !(base.Scheme == "http" && (base.Hostname() == "localhost" || base.Hostname() == "127.0.0.1" || base.Hostname() == "::1"))) {
		return nil, errors.New("invalid Gemini API base URL")
	}
	return &geminiClient{
		base: base, key: key,
		imageModel: cmp.Or(strings.TrimSpace(os.Getenv("GEMINI_MULTIMODAL_MODEL")), "gemini-2.5-flash"),
		audioModel: cmp.Or(strings.TrimSpace(os.Getenv("GEMINI_AUDIO_MODEL")), "gemini-2.5-flash"),
		http: &http.Client{
			Timeout:       45 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

type geminiFile struct {
	Name     string `json:"name"`
	URI      string `json:"uri"`
	MIMEType string `json:"mimeType"`
	State    string `json:"state"`
}

type geminiExtraction struct {
	Text               string   `json:"text"`
	Transcript         string   `json:"transcript"`
	FormattedContent   string   `json:"formatted_content"`
	Language           string   `json:"language"`
	Languages          []string `json:"languages"`
	Confidence         *float64 `json:"confidence"`
	LowConfidenceWords []string `json:"low_confidence_words"`
	KeyPhrases         []string `json:"key_phrases"`
	Type               string   `json:"need_type"`
	Severity           string   `json:"severity"`
	LocationName       string   `json:"location_name"`
	Title              string   `json:"title"`
	RequiredSkills     []string `json:"required_skills"`
	Evidence           []string `json:"evidence"`
	PeopleMention      *int     `json:"people_mentioned"`
}

const extractionShape = `{"text":"","transcript":"","formatted_content":"","language":"","languages":[],"confidence":0.0,"low_confidence_words":[],"key_phrases":[],"need_type":"","severity":"","location_name":"","title":"","required_skills":[],"evidence":[],"people_mentioned":null}`

func (g *geminiClient) extract(ctx context.Context, upload Upload, audio bool) (Extraction, error) {
	file, err := g.upload(ctx, upload)
	if err != nil {
		return Extraction{}, err
	}
	// Files are transient provider assets. Clean up even if the HTTP caller disconnects.
	defer g.deleteFile(file.Name)
	file, err = g.waitForFile(ctx, file)
	if err != nil {
		return Extraction{}, err
	}
	model := g.imageModel
	prompt := "Transcribe the survey image faithfully, preserving local-language words, line order, counts and locations. Ignore screenshot controls. Leave uncertain words flagged; never invent content. Preserve an evident table in formatted_content."
	if audio {
		model = g.audioModel
		prompt = "Transcribe the field audio faithfully in its spoken languages. Identify uncertain words and do not invent missing speech or measurements."
	}
	prompt += " Extract community need signals only when supported by the content. Return JSON matching this shape, including confidence between 0 and 1: " + extractionShape
	payload := map[string]any{
		"contents": []any{map[string]any{"parts": []any{
			map[string]any{"fileData": map[string]string{"mimeType": cmp.Or(file.MIMEType, upload.MIMEType), "fileUri": file.URI}},
			map[string]string{"text": prompt},
		}}},
		"generationConfig": map[string]string{"responseMimeType": "application/json"},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return Extraction{}, err
	}
	var response struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text    string `json:"text"`
					Thought bool   `json:"thought"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	model = strings.TrimPrefix(model, "models/")
	if err := g.jsonRequest(ctx, http.MethodPost, "/v1beta/models/"+url.PathEscape(model)+":generateContent", bytes.NewReader(raw), &response); err != nil {
		return Extraction{}, err
	}
	if len(response.Candidates) == 0 {
		return Extraction{}, ErrNoText
	}
	var output strings.Builder
	for _, part := range response.Candidates[0].Content.Parts {
		if !part.Thought {
			output.WriteString(part.Text)
		}
	}
	content := strings.TrimSpace(output.String())
	content = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(content, "\x60\x60\x60json"), "\x60\x60\x60"), "\x60\x60\x60"))
	var parsed geminiExtraction
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		return Extraction{}, ErrNoText
	}
	text := strings.TrimSpace(parsed.Text)
	if audio {
		text = strings.TrimSpace(cmp.Or(parsed.Transcript, parsed.Text))
	}
	if text == "" {
		return Extraction{}, ErrNoText
	}
	result := newExtraction(text)
	if parsed.Confidence != nil {
		result.AverageConfidence = values.ClampConfidence(*parsed.Confidence, 0)
	}
	result.Provider, result.Model = "Google Gemini", model
	if !audio && strings.TrimSpace(parsed.FormattedContent) != "" {
		result.FormattedContent = strings.TrimSpace(parsed.FormattedContent)
		result.HasTable = strings.Count(result.FormattedContent, "|") >= 2
	}
	result.LanguagesDetected = values.UniqueValues(append(append(result.LanguagesDetected, parsed.Languages...), parsed.Language)...)
	result.LowConfidenceWords = values.UniqueValues(parsed.LowConfidenceWords...)
	result.KeyPhrases = values.UniqueValues(append(result.KeyPhrases, parsed.KeyPhrases...)...)
	result.StructuredExtraction = Signals{
		Type: parsed.Type, Severity: parsed.Severity, LocationName: parsed.LocationName, Title: parsed.Title,
		RequiredSkills: values.UniqueValues(parsed.RequiredSkills...), Evidence: values.UniqueValues(append(result.StructuredExtraction.Evidence, parsed.Evidence...)...),
		Languages: result.LanguagesDetected, PeopleMention: parsed.PeopleMention,
	}
	result.Engines = []Engine{{result.Provider, result.Model, result.AverageConfidence}}
	return result, nil
}

func geminiImageMIME(mime string) bool {
	switch mime {
	case "image/png", "image/jpeg", "image/webp", "image/heic", "image/heif":
		return true
	default:
		return false
	}
}

func (g *geminiClient) endpoint(path string) string {
	return strings.TrimRight(g.base.String(), "/") + path
}

func (g *geminiClient) upload(ctx context.Context, upload Upload) (geminiFile, error) {
	metadata, err := json.Marshal(map[string]any{"file": map[string]string{"displayName": upload.ID}})
	if err != nil {
		return geminiFile{}, err
	}
	start, err := http.NewRequestWithContext(ctx, http.MethodPost, g.endpoint("/upload/v1beta/files"), bytes.NewReader(metadata))
	if err != nil {
		return geminiFile{}, err
	}
	start.Header.Set("Content-Type", "application/json")
	start.Header.Set("x-goog-api-key", g.key)
	start.Header.Set("X-Goog-Upload-Protocol", "resumable")
	start.Header.Set("X-Goog-Upload-Command", "start")
	start.Header.Set("X-Goog-Upload-Header-Content-Length", strconv.FormatInt(upload.Size, 10))
	start.Header.Set("X-Goog-Upload-Header-Content-Type", upload.MIMEType)
	res, err := g.http.Do(start)
	if err != nil {
		return geminiFile{}, ErrProviderUnavailable
	}
	uploadURL := res.Header.Get("X-Goog-Upload-URL")
	res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return geminiFile{}, ErrProviderUnavailable
	}
	target, err := url.Parse(uploadURL)
	if err != nil || target.Host != g.base.Host || target.Scheme != g.base.Scheme || target.User != nil {
		return geminiFile{}, ErrProviderUnavailable
	}
	file, err := os.Open(upload.Path)
	if err != nil {
		return geminiFile{}, err
	}
	defer file.Close()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), file)
	if err != nil {
		return geminiFile{}, err
	}
	request.ContentLength = upload.Size
	request.Header.Set("Content-Type", upload.MIMEType)
	request.Header.Set("X-Goog-Upload-Offset", "0")
	request.Header.Set("X-Goog-Upload-Command", "upload, finalize")
	res, err = g.http.Do(request)
	if err != nil {
		return geminiFile{}, ErrProviderUnavailable
	}
	defer res.Body.Close()
	var result struct {
		File geminiFile `json:"file"`
	}
	if err := decodeGeminiResponse(res, &result); err != nil {
		return geminiFile{}, err
	}
	if !validGeminiFileName(result.File.Name) {
		return geminiFile{}, ErrProviderUnavailable
	}
	return result.File, nil
}

func validGeminiFileName(name string) bool {
	id, ok := strings.CutPrefix(name, "files/")
	return ok && id != "" && !strings.ContainsFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	})
}

func (g *geminiClient) waitForFile(ctx context.Context, file geminiFile) (geminiFile, error) {
	for file.State == "PROCESSING" {
		select {
		case <-ctx.Done():
			return geminiFile{}, ctx.Err()
		case <-time.After(time.Second):
		}
		if err := g.jsonRequest(ctx, http.MethodGet, "/v1beta/"+file.Name, nil, &file); err != nil {
			return geminiFile{}, err
		}
		if !validGeminiFileName(file.Name) {
			return geminiFile{}, ErrProviderUnavailable
		}
	}
	if file.State == "FAILED" || (file.State != "" && file.State != "ACTIVE") || file.URI == "" {
		return geminiFile{}, ErrNoText
	}
	return file, nil
}

func (g *geminiClient) deleteFile(name string) {
	if !validGeminiFileName(name) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = g.jsonRequest(ctx, http.MethodDelete, "/v1beta/"+name, nil, nil)
}

func (g *geminiClient) jsonRequest(ctx context.Context, method, path string, body io.Reader, result any) error {
	req, err := http.NewRequestWithContext(ctx, method, g.endpoint(path), body)
	if err != nil {
		return err
	}
	req.Header.Set("x-goog-api-key", g.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := g.http.Do(req)
	if err != nil {
		return ErrProviderUnavailable
	}
	defer res.Body.Close()
	return decodeGeminiResponse(res, result)
}

func decodeGeminiResponse(response *http.Response, result any) error {
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("%w (HTTP %d)", ErrProviderUnavailable, response.StatusCode)
	}
	if result == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(result); err != nil {
		return ErrProviderUnavailable
	}
	return nil
}
