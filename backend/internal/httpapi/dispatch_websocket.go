package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
	"github.com/carrie-proane/HelpHive/backend/internal/postgres"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const dispatchSocketProtocol = "helphive.dispatch.v1"

func dispatchWebSocket(store postgres.TaskStore, sessions *account.Sessions, config dispatch.Config, configErr error, polls *offerPoller) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if sessions == nil || configErr != nil {
			writeAccountError(w, http.StatusServiceUnavailable, "Dispatch is unavailable.")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		token := dispatchSocketToken(r)
		if token == "" {
			writeAccountError(w, http.StatusUnauthorized, "Authentication required.")
			return
		}
		user, err := sessions.CurrentUser(ctx, token)
		switch {
		case errors.Is(err, account.ErrUnauthorized):
			writeAccountError(w, http.StatusUnauthorized, "Authentication required.")
			return
		case err != nil:
			writeAccountError(w, http.StatusServiceUnavailable, "Account lookup is unavailable.")
			return
		case user.Role != "volunteer" && user.Role != "admin" && user.Role != "ngo":
			writeAccountError(w, http.StatusForbidden, "You do not have access to dispatch.")
			return
		}
		var id, mode string
		var offer *dispatch.Offer
		target := r.URL.Query().Get("volunteerId")
		if user.Role == "volunteer" && target == "" {
			target = user.ID
		}
		if target != "" {
			if user.Role == "ngo" {
				writeAccountError(w, http.StatusForbidden, "You cannot subscribe to this volunteer stream.")
				return
			}
			id, mode, err = store.DispatchNotificationProfile(ctx, target, user)
			if err != nil {
				writeDispatchError(w, err)
				return
			}
			offer, err = store.PendingDispatchOffer(ctx, id)
			if err != nil {
				writeDispatchError(w, err)
				return
			}
		}
		cancel()
		shutdown, _ := r.Context().Value(dispatchShutdownKey{}).(<-chan struct{})
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{dispatchSocketProtocol}})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		conn.SetReadLimit(64 << 10)
		serveDispatchSocket(conn, shutdown, store, config, user, id, mode, offer, polls)
	}
}

// Browser clients can authenticate through a subprotocol without placing their
// session token in the URL. Existing Bearer and query-token clients also work.
func dispatchSocketToken(r *http.Request) string {
	if r.Header.Get("Authorization") != "" {
		return dispatchStreamToken(r)
	}
	for _, header := range r.Header.Values("Sec-WebSocket-Protocol") {
		for _, protocol := range strings.Split(header, ",") {
			if token, ok := strings.CutPrefix(strings.TrimSpace(protocol), "jwt."); ok {
				return token
			}
		}
	}
	return dispatchStreamToken(r)
}

func serveDispatchSocket(conn *websocket.Conn, shutdown <-chan struct{}, store postgres.TaskStore, config dispatch.Config, user account.User, id, mode string, offer *dispatch.Offer, polls *offerPoller) {
	// A hijacked connection has its own lifetime. Reconnect periodically to
	// revalidate the session, and close promptly during application shutdown.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	go func() {
		select {
		case <-shutdown:
			cancel()
		case <-ctx.Done():
		}
	}()
	messages := make(chan []byte, 8)
	go func() {
		defer cancel()
		for {
			kind, body, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if kind != websocket.MessageText {
				body = nil
			}
			select {
			case messages <- body:
			case <-ctx.Done():
				return
			}
		}
	}()
	last := ""
	if offer != nil {
		last = offer.ID
	}
	ready := map[string]any{
		"type": "ready", "userId": user.ID, "role": user.Role, "volunteerId": id,
		"dispatchMode": mode, "offerId": last,
		"protocol": map[string]string{"location": "volunteer_location_update", "taskIngest": "task_ingest",
			"accept": "accept_task", "decline": "decline_task", "outcome": "dispatch_outcome"},
	}
	if err := sendDispatchSocket(ctx, conn, ready); err != nil {
		return
	}
	if offer != nil {
		if err := sendDispatchSocket(ctx, conn, offer); err != nil {
			return
		}
	}
	poll := time.NewTicker(time.Second)
	defer poll.Stop()
	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case message := <-messages:
			request, stop := context.WithTimeout(ctx, 10*time.Second)
			reply := dispatchSocketAction(request, store, config, user, id, message)
			stop()
			if err := sendDispatchSocket(ctx, conn, reply); err != nil {
				return
			}
		case <-keepalive.C:
			ping, stop := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Ping(ping)
			stop()
			if err != nil {
				return
			}
		case <-poll.C:
			if id == "" {
				continue
			}
			pending, err := polls.fetch(ctx, id)
			if err != nil {
				return
			}
			switch {
			case pending == nil && last != "":
				if err := sendDispatchSocket(ctx, conn, map[string]string{"type": "task_offer_cleared"}); err != nil {
					return
				}
				last = ""
			case pending != nil && pending.ID != last:
				if err := sendDispatchSocket(ctx, conn, pending); err != nil {
					return
				}
				last = pending.ID
			}
		}
	}
}

func sendDispatchSocket(ctx context.Context, conn *websocket.Conn, payload any) error {
	write, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return wsjson.Write(write, conn, payload)
}

// Socket commands reuse the existing authenticated HTTP action handlers. This
// keeps location validation, task intake, assignment decisions and outcomes
// identical across transports. The actor is obtained from the socket session.
func dispatchSocketAction(ctx context.Context, store postgres.TaskStore, config dispatch.Config, user account.User, profileID string, message []byte) map[string]any {
	var body map[string]any
	if err := json.Unmarshal(message, &body); err != nil || body == nil {
		return socketError("WebSocket messages must be JSON objects.")
	}
	var handler func(http.ResponseWriter, *http.Request, account.User)
	var event, target string
	taskID := reportText(body, "taskId", "task_id")
	command := reportText(body, "type")
	switch command {
	case "volunteer_location_update", "status_update":
		if profileID == "" {
			return socketError("Volunteer profile required.")
		}
		handler, event, target = dispatchLocation(store, config, nil), "volunteer_status_updated", profileID
	case "task_ingest":
		if user.Role != "ngo" && user.Role != "admin" {
			return socketError("Only NGO workers or admins can ingest dispatch tasks.")
		}
		if nested, ok := body["task"].(map[string]any); ok {
			body = nested
		} else {
			// The flat protocol uses type for the command and needType for the need.
			body["type"] = reportText(body, "needType", "need_type", "category")
		}
		handler, event = createReportedTask(store), "task_ingested"
	case "accept_task", "decline_task":
		if profileID == "" {
			return socketError("Volunteer profile required.")
		}
		if taskID == "" {
			return socketError("Task ID is required.")
		}
		body["volunteerId"] = profileID
		target = taskID
		if command == "accept_task" {
			handler, event = acceptDispatchTask(store), "task_acceptance_recorded"
		} else {
			handler, event = declineDispatchTask(store), "task_decline_recorded"
		}
	case "dispatch_outcome":
		if profileID != "" && user.Role == "volunteer" {
			body["volunteerId"] = profileID
		}
		handler, event = recordDispatchOutcome(store), "dispatch_outcome_recorded"
	default:
		return socketError("Unknown dispatch WebSocket message type.")
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return socketError("Invalid dispatch request.")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "/", bytes.NewReader(encoded))
	if err != nil {
		return socketError("Invalid dispatch request.")
	}
	request.Header.Set("Content-Type", "application/json")
	request.SetPathValue("id", target)
	response := &socketActionResponse{header: make(http.Header), status: http.StatusOK}
	handler(response, request, user)
	var result map[string]any
	if err := json.Unmarshal(response.body.Bytes(), &result); err != nil || result == nil {
		return socketError("Dispatch action failed.")
	}
	if response.status >= http.StatusBadRequest {
		return socketError(reportText(result, "error"))
	}
	result["type"] = event
	if event == "task_acceptance_recorded" {
		result["taskId"] = taskID
		if assignment, ok := result["assignment"].(map[string]any); ok {
			result["assignmentId"] = assignment["id"]
		}
	}
	if event == "dispatch_outcome_recorded" {
		if outcome, ok := result["outcome"].(map[string]any); ok {
			result["outcomeId"] = outcome["id"]
		}
	}
	return result
}

func socketError(message string) map[string]any {
	if message == "" {
		message = "Dispatch action failed."
	}
	return map[string]any{"type": "error", "error": message}
}

type socketActionResponse struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (r *socketActionResponse) Header() http.Header         { return r.header }
func (r *socketActionResponse) WriteHeader(status int)      { r.status = status }
func (r *socketActionResponse) Write(p []byte) (int, error) { return r.body.Write(p) }
