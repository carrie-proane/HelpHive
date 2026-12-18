package httpapi

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"database/sql"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/postgres"
	"github.com/carrie-proane/HelpHive/backend/internal/whatsapp"
)

type whatsappConfig struct {
	token         string
	accountSID    string
	webhookURL    string
	webhookQuery  string
	from          string
	allowUnsigned bool
}

func loadWhatsAppConfig() (whatsappConfig, error) {
	config := whatsappConfig{
		token:      strings.TrimSpace(os.Getenv("TWILIO_AUTH_TOKEN")),
		accountSID: strings.TrimSpace(os.Getenv("TWILIO_ACCOUNT_SID")),
		webhookURL: strings.TrimSpace(os.Getenv("TWILIO_WEBHOOK_URL")),
		from:       strings.TrimSpace(os.Getenv("TWILIO_WHATSAPP_FROM")),
	}
	if raw := strings.TrimSpace(os.Getenv("TWILIO_ALLOW_UNSIGNED")); raw != "" {
		flag, err := strconv.ParseBool(raw)
		if err != nil {
			return whatsappConfig{}, errors.New("TWILIO_ALLOW_UNSIGNED must be a boolean")
		}
		config.allowUnsigned = flag
	}
	if config.webhookURL != "" {
		u, err := url.Parse(config.webhookURL)
		if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" ||
			(u.Scheme != "https" && u.Scheme != "http") {
			return whatsappConfig{}, errors.New("TWILIO_WEBHOOK_URL must be the complete public webhook URL")
		}
		config.webhookQuery = u.RawQuery
	}
	if config.token == "" && !config.allowUnsigned {
		return whatsappConfig{}, errors.New("WhatsApp webhook is not configured")
	}
	return config, nil
}

func registerWhatsAppRoute(mux *http.ServeMux, pool *sql.DB) {
	store := postgres.NewIntakeStore(pool)
	config, configErr := loadWhatsAppConfig()
	mux.HandleFunc("POST /api/whatsapp", func(w http.ResponseWriter, r *http.Request) {
		if pool == nil || configErr != nil {
			writeAccountError(w, http.StatusServiceUnavailable, "WhatsApp intake is not configured.")
			return
		}
		fields, err := readWhatsAppFields(w, r, config.token == "")
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeAccountError(w, http.StatusRequestEntityTooLarge, "The WhatsApp request is too large.")
			} else {
				writeAccountError(w, http.StatusBadRequest, "Invalid WhatsApp webhook payload.")
			}
			return
		}
		if config.token != "" && !validTwilioSignature(config, r, fields) {
			writeAccountError(w, http.StatusForbidden, "Invalid WhatsApp webhook signature.")
			return
		}
		if config.token != "" && config.accountSID != "" && fields.Get("AccountSid") != config.accountSID {
			writeAccountError(w, http.StatusForbidden, "Invalid WhatsApp account.")
			return
		}
		inbound, err := parseWhatsAppInbound(fields, config)
		if err != nil {
			writeAccountError(w, http.StatusBadRequest, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		result, err := store.ProcessWhatsApp(ctx, inbound)
		switch {
		case errors.Is(err, postgres.ErrWhatsAppDeliveryConflict):
			writeAccountError(w, http.StatusConflict, "The message ID has already been used.")
		case errors.Is(err, postgres.ErrWhatsAppDeskUnavailable):
			writeAccountError(w, http.StatusServiceUnavailable, "No NGO or administrator is available for WhatsApp intake.")
		case err != nil:
			writeAccountError(w, http.StatusServiceUnavailable, "WhatsApp intake is temporarily unavailable.")
		default:
			if config.token != "" {
				writeTwilioReply(w, result.Reply)
			} else {
				writeAccountResponse(w, http.StatusOK, struct {
					OK     bool    `json:"ok"`
					Reply  string  `json:"reply"`
					TaskID *string `json:"taskId,omitempty"`
				}{true, result.Reply, result.TaskID})
			}
		}
	})
}

func readWhatsAppFields(w http.ResponseWriter, r *http.Request, localMode bool) (url.Values, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind == "application/x-www-form-urlencoded" {
		if err := r.ParseForm(); err != nil {
			return nil, err
		}
		// Signature validation uses the POST parameters only. The query remains
		// part of the signed URL.
		return r.PostForm, nil
	}
	if !localMode || kind != "application/json" {
		return nil, errors.New("expected form data")
	}
	var input map[string]any
	if err := decodeAccountJSON(r, &input); err != nil {
		return nil, err
	}
	fields := make(url.Values)
	for _, name := range []string{"From", "To", "Body", "MediaUrl0", "Address", "Label", "MessageSid", "SmsMessageSid", "SmsSid", "AccountSid", "Latitude", "Longitude"} {
		switch value := input[name].(type) {
		case nil:
		case string:
			fields.Set(name, value)
		case float64:
			if name != "Latitude" && name != "Longitude" {
				return nil, errors.New("invalid WhatsApp field")
			}
			fields.Set(name, strconv.FormatFloat(value, 'f', -1, 64))
		default:
			return nil, errors.New("invalid WhatsApp field")
		}
	}
	return fields, nil
}

// Twilio signs the public URL followed by sorted, decoded form parameters.
// Constant-time HMAC comparison protects the webhook independently of JWT auth.
func validTwilioSignature(config whatsappConfig, r *http.Request, fields url.Values) bool {
	signature, err := base64.StdEncoding.DecodeString(r.Header.Get("X-Twilio-Signature"))
	if err != nil || len(signature) != sha1.Size {
		return false
	}
	signedURL := config.webhookURL
	if signedURL != "" && r.URL.RawQuery != config.webhookQuery {
		return false
	}
	if signedURL == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		signedURL = scheme + "://" + r.Host + r.URL.RequestURI()
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	mac := hmac.New(sha1.New, []byte(config.token))
	_, _ = mac.Write([]byte(signedURL))
	for _, key := range keys {
		values := slices.Clone(fields[key])
		slices.Sort(values)
		for _, value := range slices.Compact(values) {
			_, _ = mac.Write([]byte(key))
			_, _ = mac.Write([]byte(value))
		}
	}
	return hmac.Equal(signature, mac.Sum(nil))
}

var whatsappPhone = regexp.MustCompile(`^\+[1-9][0-9]{1,14}$`)

func parseWhatsAppInbound(fields url.Values, config whatsappConfig) (whatsapp.Inbound, error) {
	for _, key := range []string{"From", "To", "Body", "MediaUrl0", "Address", "Label", "MessageSid", "SmsMessageSid", "SmsSid", "AccountSid", "Latitude", "Longitude"} {
		if len(fields[key]) > 1 {
			return whatsapp.Inbound{}, errors.New("Duplicate WhatsApp webhook field.")
		}
	}
	sender := strings.TrimPrefix(strings.TrimSpace(fields.Get("From")), "whatsapp:")
	if !whatsappPhone.MatchString(sender) {
		return whatsapp.Inbound{}, errors.New("A valid WhatsApp sender number is required.")
	}
	sid := cmp.Or(strings.TrimSpace(fields.Get("MessageSid")), strings.TrimSpace(fields.Get("SmsMessageSid")), strings.TrimSpace(fields.Get("SmsSid")))
	for _, alias := range []string{"MessageSid", "SmsMessageSid", "SmsSid"} {
		if other := strings.TrimSpace(fields.Get(alias)); other != "" && other != sid {
			return whatsapp.Inbound{}, errors.New("Conflicting WhatsApp message IDs.")
		}
	}
	if (config.token != "" && sid == "") || utf8.RuneCountInString(sid) > 255 {
		return whatsapp.Inbound{}, errors.New("A valid WhatsApp message ID is required.")
	}
	result := whatsapp.Inbound{
		MessageSID: sid, From: "whatsapp:" + sender,
		To:       cmp.Or(strings.TrimSpace(fields.Get("To")), config.from, "helphive-whatsapp-bot"),
		Body:     strings.TrimSpace(fields.Get("Body")),
		MediaURL: strings.TrimSpace(fields.Get("MediaUrl0")),
		Label:    cmp.Or(strings.TrimSpace(fields.Get("Address")), strings.TrimSpace(fields.Get("Label"))),
	}
	latitude, longitude := strings.TrimSpace(fields.Get("Latitude")), strings.TrimSpace(fields.Get("Longitude"))
	if latitude != "" || longitude != "" {
		lat, latErr := strconv.ParseFloat(latitude, 64)
		lng, lngErr := strconv.ParseFloat(longitude, 64)
		coordinates := geo.Coordinates{Latitude: lat, Longitude: lng}
		if latErr != nil || lngErr != nil || geo.ValidateCoordinates(coordinates, "location") != nil {
			return whatsapp.Inbound{}, errors.New("Latitude and longitude must be valid location coordinates.")
		}
		result.Pin = &coordinates
	}
	return result, nil
}

func writeTwilioReply(w http.ResponseWriter, reply string) {
	// encoding/xml escapes any text from the report or location label.
	response := struct {
		XMLName xml.Name `xml:"Response"`
		Message string   `xml:"Message"`
	}{Message: reply}
	data, err := xml.Marshal(response)
	if err != nil {
		writeAccountError(w, http.StatusServiceUnavailable, "WhatsApp reply is unavailable.")
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(append([]byte(xml.Header), data...))
}
