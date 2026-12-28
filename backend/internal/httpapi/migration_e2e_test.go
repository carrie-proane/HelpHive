package httpapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type testJSON = map[string]any

type migrationClient struct {
	base string
	http *http.Client
}

func (c migrationClient) request(t testing.TB, method, path, token, contentType string, body io.Reader, want int) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, c.base+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 25<<20))
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != want {
		t.Fatalf("%s %s: got %d, want %d: %.1000s", method, path, res.StatusCode, want, raw)
	}
	return raw
}

func (c migrationClient) json(t testing.TB, method, path, token string, input any, want int) testJSON {
	t.Helper()
	var body io.Reader
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.NewReader(encoded)
	}
	raw := c.request(t, method, path, token, "application/json", body, want)
	var result testJSON
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("%s %s invalid JSON: %v", method, path, err)
	}
	return result
}

func field(t testing.TB, value testJSON, key string) testJSON {
	t.Helper()
	result, ok := value[key].(map[string]any)
	if !ok {
		t.Fatalf("missing object %q in %v", key, value)
	}
	return result
}

func e2eString(t testing.TB, value testJSON, key string) string {
	t.Helper()
	result, ok := value[key].(string)
	if !ok || result == "" {
		t.Fatalf("missing string %q in %v", key, value)
	}
	return result
}

func (c migrationClient) login(t testing.TB, email, password string) testJSON {
	t.Helper()
	return c.json(t, "POST", "/api/login", "", testJSON{"email": email, "password": password}, 200)
}

func (c migrationClient) upload(t testing.TB, path, token, field, name string, data []byte) testJSON {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile(field, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	raw := c.request(t, "POST", path, token, writer.FormDataContentType(), &body, 201)
	var result testJSON
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

// Run only against an isolated, freshly seeded HelpHive instance. The test
// creates test accounts, tasks, assignments and reports on the selected server.
func TestMigrationE2E(t *testing.T) {
	base := strings.TrimRight(os.Getenv("HELPHIVE_E2E_URL"), "/")
	if base == "" {
		t.Skip("set HELPHIVE_E2E_URL to an isolated seeded server")
	}
	c := migrationClient{base: base, http: &http.Client{Timeout: 90 * time.Second}}
	if ready := c.json(t, "GET", "/api/ready", "", nil, 200); ready["schemaReady"] != true {
		t.Fatal(ready)
	}
	c.json(t, "GET", "/api/health", "", nil, 200)
	admin := e2eString(t, c.login(t, "admin@helphive.org", "kindred123"), "token")
	ngo := e2eString(t, c.login(t, "ngo@helphive.org", "kindred123"), "token")
	csrSession := c.login(t, "csr@helphive.org", "kindred123")
	corporate := e2eString(t, csrSession, "token")
	company := e2eString(t, field(t, csrSession, "user"), "companyId")
	buddy := e2eString(t, c.login(t, "buddy@helphive.org", "kindred123"), "token")
	suffix := fmt.Sprint(time.Now().UnixNano())
	createVolunteer := func(t *testing.T, name string) (string, string) {
		input := testJSON{"name": name, "email": name + suffix + "@example.test", "password": "e2e-password", "role": "volunteer", "skills": []string{"logistics"}, "languages": []string{"Marathi", "English"}}
		s := c.json(t, "POST", "/api/signup", "", input, 201)
		c.json(t, "POST", "/api/signup", "", input, 409)
		return e2eString(t, s, "token"), e2eString(t, field(t, s, "user"), "id")
	}
	volunteer, volunteerID := createVolunteer(t, "migration-volunteer")
	t.Run("accounts, roles and dashboards", func(t *testing.T) {
		c.json(t, "POST", "/api/login", "", testJSON{"email": "admin@helphive.org", "password": "wrong"}, 401)
		c.json(t, "GET", "/api/me", "", nil, 401)
		updated := c.json(t, "PUT", "/api/profile", volunteer, testJSON{"name": "Migration Volunteer", "skills": []string{"logistics"}}, 200)
		if field(t, updated, "user")["name"] != "Migration Volunteer" {
			t.Fatal(updated)
		}
		for _, path := range []string{"/api/me", "/api/leaderboard", "/api/overview", "/api/issues", "/api/alerts", "/api/ngos", "/api/tasks"} {
			c.json(t, "GET", path, volunteer, nil, 200)
		}
		for _, path := range []string{"/api/admin-summary", "/api/review-queue", "/api/dispatch/spatial-index", "/dispatch/spatial-index"} {
			c.json(t, "GET", path, admin, nil, 200)
			c.json(t, "GET", path, volunteer, nil, 403)
		}
		c.json(t, "GET", "/api/users/"+volunteerID+"/trust", admin, nil, 200)
		c.json(t, "GET", "/users/"+volunteerID+"/trust", admin, nil, 200)
		c.json(t, "POST", "/api/ngos", corporate, testJSON{"name": "Migration NGO", "email": "migration-ngo" + suffix + "@example.test", "password": "e2e-password", "baseLocation": "Pune"}, 201)
	})
	t.Run("verified reports and trust", func(t *testing.T) {
		body := testJSON{"title": "Verification test", "description": "Food need for a few families", "type": "food", "severity": "stable", "gps_lat": 18.79, "gps_lng": 73.99, "device_timestamp": time.Now().UTC().Format(time.RFC3339Nano)}
		first := field(t, c.json(t, "POST", "/api/tasks", volunteer, body, 201), "task")
		id := e2eString(t, first, "id")
		retry := field(t, c.json(t, "POST", "/tasks", volunteer, body, 201), "task")
		if retry["id"] != id {
			t.Fatal("report retry created a second task")
		}
		c.json(t, "POST", "/tasks/"+id+"/confirm", buddy, testJSON{"gps_lat": 18.79, "gps_lng": 73.99}, 200)
		c.json(t, "POST", "/api/tasks/"+id+"/confirm", buddy, testJSON{}, 409)
		resolved := c.json(t, "PATCH", "/tasks/"+id+"/resolve", admin, testJSON{"valid": true}, 200)
		if field(t, resolved, "task")["status"] != "confirmed" {
			t.Fatal(resolved)
		}
		c.json(t, "PATCH", "/api/tasks/"+id+"/resolve", admin, testJSON{"valid": true}, 200)
	})
	t.Run("manual intake, vetting and review", func(t *testing.T) {
		c.json(t, "POST", "/api/manual-need", ngo, testJSON{"description": "Food delivery for a few families in Kothrud"}, 201)
		need := field(t, c.json(t, "POST", "/api/manual-need", ngo, testJSON{"description": "Critical medical emergency, many injured people in Shivajinagar"}, 201), "need")
		if need["status"] != "pending_vetting" {
			t.Fatal(need)
		}
		c.json(t, "GET", "/api/coordinators/vetting-queue", ngo, nil, 200)
		c.json(t, "POST", "/api/tasks/"+e2eString(t, need, "id")+"/vet", ngo, testJSON{"approved": true}, 200)
		queue := c.json(t, "GET", "/api/review-queue", admin, nil, 200)
		items, _ := queue["items"].([]any)
		if len(items) > 0 {
			id := e2eString(t, items[0].(map[string]any), "id")
			c.json(t, "PUT", "/api/needs/"+id, admin, testJSON{"correctedText": "Food assistance needed in Kothrud", "severity": "stable"}, 200)
		}
	})
	makeTask := func(t *testing.T, title string, lat, lng float64) string {
		t.Helper()
		body := testJSON{"title": title, "description": "Food delivery for a few families", "type": "food", "severity": "stable", "locationName": "Test locality", "location": testJSON{"lat": lat, "lng": lng}, "requiredSkills": []string{"logistics"}, "requiredLanguages": []string{"Marathi"}}
		return e2eString(t, field(t, c.json(t, "POST", "/api/tasks", ngo, body, 201), "task"), "id")
	}
	t.Run("nearby, assignments, completion and SOS", func(t *testing.T) {
		c.json(t, "POST", "/volunteers/"+volunteerID+"/location", volunteer, testJSON{"lat": 18.8, "lng": 74.1, "status": "available", "dispatchMode": "volunteer_choice"}, 200)
		id := makeTask(t, "Manual assignment test", 18.8001, 74.1)
		nearby := c.json(t, "GET", "/tasks/nearby?radiusMeters=1000", volunteer, nil, 200)
		found := false
		for _, item := range nearby["tasks"].([]any) {
			if item.(map[string]any)["id"] == id {
				found = true
			}
		}
		if !found {
			t.Fatal("task missing in nearby list")
		}
		c.json(t, "POST", "/tasks/"+id+"/accept", volunteer, testJSON{}, 200)
		c.json(t, "POST", "/tasks/"+id+"/decline", volunteer, testJSON{"notes": "Test decline"}, 200)
		id = makeTask(t, "Volunteer completion test", 18.8001, 74.1)
		c.json(t, "POST", "/api/tasks/"+id+"/volunteer", volunteer, testJSON{}, 200)
		c.json(t, "POST", "/api/tasks/"+id+"/complete", volunteer, testJSON{"notes": "Delivered"}, 200)
		feedback := testJSON{"rating": 5, "verified": true, "comments": "Completed successfully"}
		first := field(t, c.json(t, "POST", "/api/tasks/"+id+"/feedback", volunteer, feedback, 200), "feedback")
		second := field(t, c.json(t, "POST", "/api/tasks/"+id+"/feedback", volunteer, feedback, 200), "feedback")
		if first["id"] != second["id"] {
			t.Fatal("feedback retry changed ID")
		}
		sos := field(t, c.json(t, "POST", "/api/volunteers/sos", volunteer, testJSON{"latitude": 18.8, "longitude": 74.1}, 201), "alert")
		id = e2eString(t, sos, "id")
		retry := field(t, c.json(t, "POST", "/api/volunteers/sos", volunteer, testJSON{"latitude": 18.8, "longitude": 74.1}, 200), "alert")
		if retry["id"] != id {
			t.Fatal("duplicate SOS")
		}
		c.json(t, "GET", "/api/sos/active", ngo, nil, 200)
		c.json(t, "POST", "/api/sos/"+id+"/resolve", ngo, testJSON{}, 200)
	})
	t.Run("automatic dispatch and WebSocket", func(t *testing.T) {
		auto, id := createVolunteer(t, "migration-auto")
		// Keep repeated test runs geographically separated from older test volunteers.
		latitude := 20 + float64(time.Now().Unix()%400)/10
		locationPath := "/api/volunteers/" + id + "/location"
		c.json(t, "POST", locationPath, auto, testJSON{"lat": latitude, "lng": 74.2, "status": "available", "dispatchMode": "auto_assign"}, 200)
		defer c.json(t, "POST", locationPath, auto, testJSON{"dispatchMode": "volunteer_choice", "status": "offline"}, 200)
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		endpoint := strings.Replace(base, "http", "ws", 1) + "/dispatch/ws"
		conn, _, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{Subprotocols: []string{"helphive.dispatch.v1", "jwt." + auto}})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.CloseNow()
		var event testJSON
		if err := wsjson.Read(ctx, conn, &event); err != nil || event["type"] != "ready" {
			t.Fatalf("ready: %v %v", event, err)
		}
		taskID := makeTask(t, "Automatically dispatched test", latitude+0.0001, 74.2)
		if err := wsjson.Read(ctx, conn, &event); err != nil || event["type"] != "task_assigned" {
			t.Fatalf("offer: %v %v", event, err)
		}
		offeredTask := field(t, event, "task")
		if offeredTask["id"] != taskID {
			t.Fatal(event)
		}
		if os.Getenv("HELPHIVE_E2E_PROVIDERS") == "true" && (event["routeProvider"] != "osrm" || offeredTask["routeTimeSeconds"] != float64(120)) {
			t.Fatalf("simulated road estimate was not used: %v", event)
		}
		assignment := e2eString(t, event, "id")
		if err := wsjson.Write(ctx, conn, testJSON{"type": "accept_task", "taskId": taskID}); err != nil {
			t.Fatal(err)
		}
		if err := wsjson.Read(ctx, conn, &event); err != nil || event["type"] != "task_acceptance_recorded" {
			t.Fatalf("accept: %v %v", event, err)
		}
		if event["assignmentId"] != assignment {
			t.Fatal(event)
		}
		c.json(t, "POST", "/api/dispatch/outcomes", auto, testJSON{"taskId": taskID, "assignmentId": assignment, "outcome": "accepted"}, 200)
		c.json(t, "POST", "/api/tasks/"+taskID+"/complete", auto, testJSON{"notes": "Test complete"}, 200)
		c.json(t, "POST", "/api/match", admin, testJSON{}, 200)
	})
	t.Run("CSR reports", func(t *testing.T) {
		for _, path := range []string{"/api/companies", "/api/companies/" + company + "/csr-stats", "/api/csr-report"} {
			c.json(t, "GET", path, corporate, nil, 200)
		}
		c.json(t, "GET", "/api/csr-report", volunteer, nil, 403)
		report := c.json(t, "POST", "/api/companies/"+company+"/report", corporate, testJSON{}, 201)
		path := e2eString(t, report, "downloadUrl")
		pdf := c.request(t, "GET", path, corporate, "", nil, 200)
		if !bytes.HasPrefix(pdf, []byte("%PDF-")) || len(pdf) < 1000 {
			t.Fatal("invalid PDF download")
		}
		c.request(t, "GET", path, volunteer, "", nil, 403)
	})
	t.Run("OCR and protected evidence", func(t *testing.T) {
		imagePath := os.Getenv("HELPHIVE_E2E_SURVEY")
		if imagePath == "" {
			imagePath = "testdata/migration-survey.png"
		}
		image, err := os.ReadFile(imagePath)
		if err != nil {
			t.Fatal(err)
		}
		survey := c.upload(t, "/api/surveys", ngo, "image", "survey.png", image)
		results := survey["results"].([]any)
		page := results[0].(map[string]any)
		path := e2eString(t, page, "imageUrl")
		ocr := field(t, page, "ocr")
		engines, _ := ocr["engines"].([]any)
		localOCR := false
		for _, engine := range engines {
			if engine.(map[string]any)["provider"] == "Tesseract" {
				localOCR = true
			}
		}
		if !localOCR {
			t.Fatalf("survey did not use Tesseract: %v", engines)
		}
		if got := c.request(t, "GET", path, ngo, "", nil, 200); !bytes.Equal(got, image) {
			t.Fatal("uploaded evidence changed")
		}
		c.request(t, "GET", path, volunteer, "", nil, 403)
		otherNGO := e2eString(t, c.login(t, "migration-ngo"+suffix+"@example.test", "e2e-password"), "token")
		c.request(t, "GET", path, otherNGO, "", nil, 404)
	})
	t.Run("simulated voice and WhatsApp", func(t *testing.T) {
		if os.Getenv("HELPHIVE_E2E_PROVIDERS") != "true" {
			t.Skip("enable simulated provider checks with HELPHIVE_E2E_PROVIDERS=true")
		}
		voice := c.upload(t, "/api/voice", ngo, "audio", "recording.wav", testWAV())
		path := e2eString(t, voice, "audioUrl")
		c.request(t, "GET", path, ngo, "", nil, 200)
		if review, ok := voice["reviewId"].(string); ok && review != "" {
			c.json(t, "PUT", "/api/needs/"+review+"/reject", admin, nil, 200)
		}
		from := "whatsapp:+1555" + suffix[len(suffix)-7:]
		for i, body := range []string{"Kothrud", "food", "stable"} {
			input := testJSON{"From": from, "Body": body, "MessageSid": fmt.Sprintf("SM%s%d", suffix, i)}
			result := c.json(t, "POST", "/api/whatsapp", "", input, 200)
			if i == 2 {
				id := e2eString(t, result, "taskId")
				retry := c.json(t, "POST", "/api/whatsapp", "", input, 200)
				if retry["taskId"] != id {
					t.Fatal("webhook retry created another task")
				}
			}
		}
	})
}

// A short, valid PCM WAV fixture for the simulated transcription provider.
func testWAV() []byte {
	const sampleCount = 800
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+sampleCount*2))
	b.WriteString("WAVEfmt ")
	for _, value := range []any{uint32(16), uint16(1), uint16(1), uint32(8000), uint32(16000), uint16(2), uint16(16)} {
		binary.Write(&b, binary.LittleEndian, value)
	}
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(sampleCount*2))
	b.Write(make([]byte, sampleCount*2))
	return b.Bytes()
}

// BenchmarkTaskFeed exercises authenticated database reads and JSON responses
// over a real connection. Keep login and seed creation outside the timed loop.
func BenchmarkTaskFeed(b *testing.B) {
	base := strings.TrimRight(os.Getenv("HELPHIVE_E2E_URL"), "/")
	if base == "" {
		b.Skip("run make integration to benchmark an isolated stack")
	}
	c := migrationClient{base: base, http: &http.Client{Timeout: 10 * time.Second}}
	session := c.login(b, "volunteer@helphive.org", "kindred123")
	token := e2eString(b, session, "token")
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			req, err := http.NewRequestWithContext(b.Context(), "GET", base+"/api/tasks", nil)
			if err != nil {
				b.Error(err)
				return
			}
			req.Header.Set("Authorization", "Bearer "+token)
			res, err := c.http.Do(req)
			if err != nil {
				b.Error(err)
				return
			}
			_, err = io.Copy(io.Discard, res.Body)
			res.Body.Close()
			if err != nil || res.StatusCode != 200 {
				b.Errorf("task list HTTP %d, read error %v", res.StatusCode, err)
				return
			}
		}
	})
}
