// The local provider simulator supports the routing and Gemini requests used
// by the isolated end-to-end suite. It never contacts an external provider.
package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const address = "127.0.0.1:58095"

type object = map[string]any

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /route/v1/driving/", route)
	mux.HandleFunc("POST /upload/v1beta/files", startUpload)
	mux.HandleFunc("POST /mock-upload", finishUpload)
	mux.HandleFunc("POST /v1beta/models/", generate)
	mux.HandleFunc("DELETE /v1beta/files/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	server := &http.Server{Addr: address, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}

func route(w http.ResponseWriter, _ *http.Request) {
	respond(w, object{"code": "Ok", "routes": []object{{"distance": 1200, "duration": 120}}})
}

func startUpload(w http.ResponseWriter, r *http.Request) {
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		http.Error(w, "invalid file metadata", http.StatusBadRequest)
		return
	}
	mime := r.Header.Get("X-Goog-Upload-Header-Content-Type")
	w.Header().Set("X-Goog-Upload-URL", "http://"+address+"/mock-upload?mime="+url.QueryEscape(mime))
	w.WriteHeader(http.StatusOK)
}

func finishUpload(w http.ResponseWriter, r *http.Request) {
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		http.Error(w, "invalid file upload", http.StatusBadRequest)
		return
	}
	respond(w, object{"file": object{"name": "files/test-file", "uri": "http://" + address + "/test-file",
		"mimeType": r.URL.Query().Get("mime"), "state": "ACTIVE"}})
}

func generate(w http.ResponseWriter, r *http.Request) {
	var input object
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		http.Error(w, "invalid generation request", http.StatusBadRequest)
		return
	}
	raw, _ := json.Marshal(input)
	confidence := 0.98
	words := []string{}
	if strings.Contains(string(raw), "audio/") {
		confidence = 0.55
		words = []string{"families"}
	}
	payload, _ := json.Marshal(object{
		"text": "Food delivery needed for a few families in Kothrud", "transcript": "Food delivery needed for a few families in Kothrud",
		"language": "English", "languages": []string{"English"}, "confidence": confidence, "low_confidence_words": words,
		"need_type": "food", "severity": "stable", "location_name": "Kothrud", "title": "Food delivery in Kothrud", "required_skills": []string{"logistics"},
	})
	respond(w, object{"candidates": []object{{"content": object{"parts": []object{{"text": string(payload)}}}}}})
}

func respond(w http.ResponseWriter, payload object) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}
