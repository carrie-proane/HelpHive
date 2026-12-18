package httpapi

import (
	"net/http/httptest"
	"net/url"
	"testing"
)

// Published form signature vector from Twilio's request security documentation.
func TestTwilioSignature(t *testing.T) {
	config := whatsappConfig{
		token:        "12345",
		webhookURL:   "https://example.com/myapp.php?foo=1&bar=2",
		webhookQuery: "foo=1&bar=2",
	}
	fields := url.Values{
		"CallSid": {"CA1234567890ABCDE"},
		"Caller":  {"+14158675310"},
		"Digits":  {"1234"},
		"From":    {"+14158675310"},
		"To":      {"+18005551212"},
	}
	request := httptest.NewRequest("POST", "http://local/api/whatsapp?foo=1&bar=2", nil)
	request.Header.Set("X-Twilio-Signature", "L/OH5YylLD5NRKLltdqwSvS0BnU=")
	if !validTwilioSignature(config, request, fields) {
		t.Fatal("published Twilio signature was rejected")
	}
	fields.Set("Digits", "4321")
	if validTwilioSignature(config, request, fields) {
		t.Fatal("modified form passed signature validation")
	}
	fields.Set("Digits", "1234")
	request.URL.RawQuery = "foo=2&bar=2"
	if validTwilioSignature(config, request, fields) {
		t.Fatal("modified query passed signature validation")
	}
	request.URL.RawQuery = "foo=1&bar=2"
	request.Header.Del("X-Twilio-Signature")
	if validTwilioSignature(config, request, fields) {
		t.Fatal("unsigned request passed signature validation")
	}
}
