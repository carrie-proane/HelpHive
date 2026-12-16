package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
	"github.com/carrie-proane/HelpHive/backend/internal/postgres"
)

type dispatchShutdownKey struct{}

// WithDispatchShutdown lets notification streams finish before HTTP shutdown
// without cancelling other active HTTP requests.
func WithDispatchShutdown(ctx context.Context, shutdown <-chan struct{}) context.Context {
	return context.WithValue(ctx, dispatchShutdownKey{}, shutdown)
}

func dispatchNotifications(store postgres.TaskStore, sessions *account.Sessions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if sessions == nil {
			writeAccountError(w, http.StatusServiceUnavailable, "Dispatch is unavailable.")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		token := dispatchStreamToken(r)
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
		case user.Role != "volunteer" && user.Role != "admin":
			writeAccountError(w, http.StatusForbidden, "You do not have access to this route.")
			return
		}
		id, mode, err := store.DispatchNotificationProfile(ctx, r.PathValue("id"), user)
		if errors.Is(err, dispatch.ErrVolunteerAccess) {
			writeAccountError(w, http.StatusForbidden, "You cannot subscribe to this volunteer stream.")
			return
		}
		if err != nil {
			writeDispatchError(w, err)
			return
		}
		offer, err := store.PendingDispatchOffer(ctx, id)
		if err != nil {
			writeDispatchError(w, err)
			return
		}
		cancel()
		streamDispatchOffers(w, r.Context(), store, id, mode, offer)
	}
}

func dispatchStreamToken(r *http.Request) string {
	header := r.Header.Get("Authorization")
	if header == "" {
		// Older EventSource clients supplied their token as a query parameter.
		return r.URL.Query().Get("token")
	}
	scheme, token, _ := strings.Cut(header, " ")
	if strings.EqualFold(scheme, "Bearer") {
		return token
	}
	return ""
}

func streamDispatchOffers(w http.ResponseWriter, ctx context.Context, store postgres.TaskStore, id, mode string, offer *dispatch.Offer) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	last := ""
	if offer != nil {
		last = offer.ID
	}
	if err := writeDispatchEvent(w, controller, "ready", struct {
		VolunteerID string `json:"volunteerId"`
		Mode        string `json:"dispatchMode"`
		OfferID     string `json:"offerId"`
	}{VolunteerID: id, Mode: mode, OfferID: last}); err != nil {
		return
	}

	if offer != nil {
		if err := writeDispatchEvent(w, controller, "dispatch", offer); err != nil {
			return
		}
	}
	poll := time.NewTicker(2 * time.Second)
	defer poll.Stop()
	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()
	// Reconnect periodically so a long-lived tab rechecks its session.
	lifetime := time.NewTimer(5 * time.Minute)
	defer lifetime.Stop()
	shutdown, _ := ctx.Value(dispatchShutdownKey{}).(<-chan struct{})
	for {
		select {
		case <-ctx.Done():
			return
		case <-shutdown:
			return
		case <-lifetime.C:
			return
		case <-keepalive.C:
			if err := writeDispatchFrame(w, controller, ": keepalive\n\n"); err != nil {
				return
			}
		case <-poll.C:
			pending, err := fetchDispatchOffer(ctx, store, id)
			if err != nil {
				return
			}
			switch {
			case pending == nil && last != "":
				cleared := struct {
					Type string `json:"type"`
				}{Type: "task_offer_cleared"}
				if err := writeDispatchEvent(w, controller, "dispatch", cleared); err != nil {
					return
				}
				last = ""
			case pending != nil && pending.ID != last:
				if err := writeDispatchEvent(w, controller, "dispatch", pending); err != nil {
					return
				}
				last = pending.ID
			}
		}
	}
}

func fetchDispatchOffer(ctx context.Context, store postgres.TaskStore, id string) (*dispatch.Offer, error) {
	query, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return store.PendingDispatchOffer(query, id)
}

func writeDispatchEvent(w http.ResponseWriter, controller *http.ResponseController, name string, body any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return writeDispatchFrame(w, controller, fmt.Sprintf("event: %s\ndata: %s\n\n", name, data))
}

func writeDispatchFrame(w http.ResponseWriter, controller *http.ResponseController, frame string) error {
	_ = controller.SetWriteDeadline(time.Now().Add(5 * time.Second))
	defer controller.SetWriteDeadline(time.Time{})
	if _, err := fmt.Fprint(w, frame); err != nil {
		return err
	}
	return controller.Flush()
}
