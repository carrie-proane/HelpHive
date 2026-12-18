package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/media"
	"github.com/carrie-proane/HelpHive/backend/internal/postgres"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

type uploadError struct {
	status  int
	message string
}

func (e uploadError) Error() string { return e.message }

func registerMediaIntakeRoutes(mux *http.ServeMux, pool *sql.DB, sessions *account.Sessions) {
	store := postgres.NewIntakeStore(pool)
	extractor, configErr := media.NewExtractor()
	for _, route := range []struct {
		pattern string
		handle  func(http.ResponseWriter, *http.Request, account.User)
	}{
		{"POST /api/surveys", surveyUpload(store, extractor, configErr)},
		{"POST /api/voice", voiceUpload(store, extractor, configErr)},
		{"GET /api/report-media/{id}", reportMedia(store)},
	} {
		if pool == nil || sessions == nil {
			mux.HandleFunc(route.pattern, func(w http.ResponseWriter, _ *http.Request) {
				writeAccountError(w, http.StatusServiceUnavailable, "Report intake is unavailable.")
			})
			continue
		}
		mux.HandleFunc(route.pattern, func(w http.ResponseWriter, r *http.Request) {
			withAccount(sessions, func(w http.ResponseWriter, _ *http.Request, actor account.User) {
				if actor.Role != "admin" && actor.Role != "ngo" {
					writeAccountError(w, http.StatusForbidden, "You do not have access to this route.")
					return
				}
				// Account authentication retains its usual short deadline, while
				// media processing uses the original request cancellation.
				ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
				defer cancel()
				route.handle(w, r.WithContext(ctx), actor)
			})(w, r)
		})
	}
}

type surveySummary struct {
	SubmittedCount int `json:"submittedCount"`
	ProcessedCount int `json:"processedCount"`
	PassedCount    int `json:"passedCount"`
	FlaggedCount   int `json:"flaggedCount"`
	FailedCount    int `json:"failedCount"`
}

func surveyUpload(store postgres.IntakeStore, extractor *media.Extractor, configErr error) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, actor account.User) {
		if configErr != nil {
			writeMediaError(w, media.ErrProviderUnavailable)
			return
		}
		files, cleanup, err := readUploads(w, r, "image", media.MaxSurveyFiles)
		if err != nil {
			writeMediaError(w, err)
			return
		}
		defer cleanup()
		urls := make([]string, 0, len(files))
		for _, file := range files {
			urls = append(urls, file.URL())
		}
		pages := make([]media.SurveyPage, 0, len(files))
		summary := surveySummary{SubmittedCount: len(files)}
		unavailable := 0
		for _, file := range files {
			if r.Context().Err() != nil {
				writeMediaError(w, r.Context().Err())
				return
			}
			page := media.SurveyPage{Filename: file.Filename, ImageURL: file.URL(), ImageURLs: urls}
			extraction, err := extractor.Survey(r.Context(), file)
			if err != nil {
				summary.FailedCount++
				page.Error = "No readable text could be extracted from this image."
				if errors.Is(err, media.ErrProviderUnavailable) {
					unavailable++
					page.Error = "An OCR engine was unavailable."
				}
			} else {
				summary.ProcessedCount++
				page.OCR = &extraction
				page.CapturedClearly = !extractor.NeedsReview(extraction)
				if page.CapturedClearly {
					summary.PassedCount++
				}
			}
			pages = append(pages, page)
		}
		if summary.ProcessedCount == 0 {
			if unavailable == len(files) {
				writeMediaError(w, media.ErrProviderUnavailable)
			} else {
				writeMediaError(w, media.ErrNoText)
			}
			return
		}
		merged := media.MergeSurvey(pages)
		for _, page := range pages {
			if page.OCR == nil {
				merged.LowConfidenceWords = append(merged.LowConfidenceWords, "Unreadable page: "+page.Filename)
			}
		}
		needsReview := summary.PassedCount < summary.SubmittedCount || extractor.NeedsReview(merged)
		need, reviewID, err := store.CreateMediaNeed(r.Context(), actor.ID, "ocr", merged, files, needsReview)
		if err != nil {
			writeMediaError(w, err)
			return
		}
		if reviewID != nil {
			summary.FlaggedCount = 1
		}
		writeAccountResponse(w, http.StatusCreated, struct {
			Summary  surveySummary      `json:"summary"`
			Task     postgres.MediaNeed `json:"task"`
			Merged   media.Extraction   `json:"merged"`
			ReviewID *string            `json:"reviewId"`
			Results  []media.SurveyPage `json:"results"`
		}{summary, need, merged, reviewID, pages})
	}
}

func voiceUpload(store postgres.IntakeStore, extractor *media.Extractor, configErr error) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, actor account.User) {
		if configErr != nil {
			writeMediaError(w, media.ErrProviderUnavailable)
			return
		}
		files, cleanup, err := readUploads(w, r, "audio", 1)
		if err != nil {
			writeMediaError(w, err)
			return
		}
		defer cleanup()
		transcript, err := extractor.Transcribe(r.Context(), files[0])
		if err != nil {
			writeMediaError(w, err)
			return
		}
		need, reviewID, err := store.CreateMediaNeed(r.Context(), actor.ID, "voice", transcript, files, extractor.NeedsReview(transcript))
		if err != nil {
			writeMediaError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusCreated, struct {
			Transcript media.Extraction   `json:"transcript"`
			Need       postgres.MediaNeed `json:"need"`
			ReviewID   *string            `json:"reviewId"`
			AudioURL   string             `json:"audioUrl"`
		}{transcript, need, reviewID, files[0].URL()})
	}
}

func reportMedia(store postgres.IntakeStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, actor account.User) {
		file, err := store.ReadReportMedia(r.Context(), r.PathValue("id"), actor)
		if err != nil {
			writeMediaError(w, err)
			return
		}
		w.Header().Set("Content-Type", file.ContentType)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": file.Filename}))
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(file.Data)
	}
}

// readUploads streams multipart parts to a request-scoped temporary directory.
// Every file and the total multipart request are bounded independently.
func readUploads(w http.ResponseWriter, r *http.Request, field string, limit int) ([]media.Upload, func(), error) {
	r.Body = http.MaxBytesReader(w, r.Body, int64(media.MaxFileSize*limit)+(1<<20))
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(90 * time.Second))
	defer controller.SetReadDeadline(time.Time{})
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, nil, uploadError{http.StatusBadRequest, "Expected a multipart file upload."}
	}
	dir, err := os.MkdirTemp("", "helphive-intake-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	complete := false
	defer func() {
		if !complete {
			cleanup()
		}
	}()
	files := make([]media.Upload, 0, limit)
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, uploadReadError(err)
		}
		if part.FileName() == "" {
			part.Close()
			continue
		}
		if part.FormName() != field {
			return nil, nil, uploadError{http.StatusBadRequest, "Unexpected upload field."}
		}
		if len(files) >= limit {
			return nil, nil, uploadError{http.StatusBadRequest, "Too many files in this upload."}
		}
		id := values.CreateID("media")
		filename := filepath.Base(part.FileName())
		path := filepath.Join(dir, id)
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return nil, nil, err
		}
		size, copyErr := io.Copy(file, io.LimitReader(part, int64(media.MaxFileSize)+1))
		closeErr := file.Close()
		if copyErr != nil {
			return nil, nil, uploadReadError(copyErr)
		}
		if closeErr != nil {
			return nil, nil, closeErr
		}
		if size > media.MaxFileSize {
			return nil, nil, uploadError{http.StatusRequestEntityTooLarge, "Each file must be at most 20 MB."}
		}
		if size == 0 {
			return nil, nil, uploadError{http.StatusBadRequest, "Uploaded files must contain data."}
		}
		part.Close()
		contentType, err := uploadMIME(path, field)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, media.Upload{ID: id, Filename: filename, Path: path, MIMEType: contentType, Size: size})
	}
	if len(files) == 0 {
		return nil, nil, uploadError{http.StatusBadRequest, "Please upload at least one " + field + " file."}
	}
	complete = true
	return files, cleanup, nil
}

func uploadReadError(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return uploadError{http.StatusRequestEntityTooLarge, "The upload is too large."}
	}
	return uploadError{http.StatusBadRequest, "The multipart upload could not be read."}
}

func uploadMIME(path, field string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	header := make([]byte, 512)
	n, err := io.ReadFull(file, header)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}
	header = header[:n]
	kind := http.DetectContentType(header)
	if field == "image" {
		switch kind {
		case "image/jpeg", "image/png", "image/gif":
			if _, err := file.Seek(0, io.SeekStart); err != nil {
				return "", err
			}
			config, _, err := image.DecodeConfig(file)
			if err != nil {
				return "", uploadError{http.StatusUnprocessableEntity, "The image file could not be decoded."}
			}
			if int64(config.Width)*int64(config.Height) > 50_000_000 {
				return "", uploadError{http.StatusRequestEntityTooLarge, "The image dimensions are too large."}
			}
			return kind, nil
		case "image/webp", "image/bmp", "image/tiff":
			return kind, nil
		}
		if len(header) >= 4 && (string(header[:4]) == "II*\x00" || string(header[:4]) == "MM\x00*") {
			return "image/tiff", nil
		}
		if len(header) >= 12 && string(header[4:8]) == "ftyp" {
			switch string(header[8:12]) {
			case "heic", "heix", "hevc", "hevx":
				return "image/heic", nil
			case "mif1", "msf1":
				return "image/heif", nil
			}
		}
		return "", uploadError{http.StatusUnsupportedMediaType, "Unsupported survey image format."}
	}
	switch kind {
	case "audio/wave", "audio/wav", "audio/x-wav":
		return "audio/wav", nil
	case "audio/mpeg", "audio/ogg", "audio/flac", "audio/aac", "audio/aiff":
		return kind, nil
	case "application/ogg":
		return "audio/ogg", nil
	case "video/webm", "audio/webm":
		return "audio/webm", nil
	case "video/mp4", "audio/mp4":
		return "audio/mp4", nil
	}
	if len(header) >= 4 {
		switch {
		case string(header[:4]) == "fLaC":
			return "audio/flac", nil
		case len(header) >= 12 && string(header[:4]) == "FORM" && (string(header[8:12]) == "AIFF" || string(header[8:12]) == "AIFC"):
			return "audio/aiff", nil
		case header[0] == 0xff && header[1]&0xf6 == 0xf0:
			return "audio/aac", nil
		case header[0] == 0xff && header[1]&0xe0 == 0xe0:
			return "audio/mpeg", nil
		}
	}
	return "", uploadError{http.StatusUnsupportedMediaType, "Unsupported audio format."}
}

func writeMediaError(w http.ResponseWriter, err error) {
	var invalid uploadError
	switch {
	case errors.As(err, &invalid):
		writeAccountError(w, invalid.status, invalid.message)
	case errors.Is(err, media.ErrNoText):
		writeAccountError(w, http.StatusUnprocessableEntity, "No readable text could be extracted from the uploaded media.")
	case errors.Is(err, media.ErrGeminiRequired):
		writeAccountError(w, http.StatusServiceUnavailable, "GEMINI_API_KEY is required for voice transcription.")
	case errors.Is(err, postgres.ErrMediaNotFound):
		writeAccountError(w, http.StatusNotFound, "Report media not found.")
	default:
		writeAccountError(w, http.StatusServiceUnavailable, "Report intake is temporarily unavailable.")
	}
}
