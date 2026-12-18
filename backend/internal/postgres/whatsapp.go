package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/carrie-proane/HelpHive/backend/internal/values"
	"github.com/carrie-proane/HelpHive/backend/internal/whatsapp"
)

var (
	ErrWhatsAppDeskUnavailable  = errors.New("no NGO or administrator is available for WhatsApp intake")
	ErrWhatsAppDeliveryConflict = errors.New("message ID belongs to a different sender")
)

type WhatsAppReply struct {
	Reply  string
	TaskID *string
}

// ProcessWhatsApp atomically stores the inbound message, conversation state,
// any resulting task, and the reply. A repeated MessageSid changes none of them.
func (s IntakeStore) ProcessWhatsApp(ctx context.Context, inbound whatsapp.Inbound) (WhatsAppReply, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return WhatsAppReply{}, err
	}
	defer tx.Rollback()
	if inbound.MessageSID != "" {
		previous, repeated, err := claimWhatsAppDelivery(ctx, tx, inbound)
		if err != nil {
			return WhatsAppReply{}, err
		}
		if repeated {
			return previous, tx.Commit()
		}
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO intake_sessions (id, phone_number, step, pending_payload, last_inbound_at)
		VALUES ($1,$2,$3,'{}'::jsonb,now()) ON CONFLICT (phone_number) DO NOTHING
	`, values.CreateID("session"), inbound.From, whatsapp.AwaitingLocation); err != nil {
		return WhatsAppReply{}, err
	}
	var session whatsapp.Session
	var payload []byte
	err = tx.QueryRowContext(ctx, `
		SELECT step, COALESCE(pending_payload,'{}'::jsonb)
		FROM intake_sessions WHERE phone_number = $1 FOR UPDATE
	`, inbound.From).Scan(&session.Step, &payload)
	if err != nil {
		return WhatsAppReply{}, err
	}
	if err := json.Unmarshal(payload, &session.Pending); err != nil {
		// Recover historical sessions whose pending payload no longer has valid fields.
		session = whatsapp.Session{Step: whatsapp.AwaitingLocation}
	}

	next, reply, need := whatsapp.Advance(session, inbound)
	result := WhatsAppReply{Reply: reply}
	if need != nil {
		var reporterID string
		err := tx.QueryRowContext(ctx, `
			SELECT id FROM users WHERE role IN ('ngo','admin')
			ORDER BY CASE WHEN role='ngo' THEN 0 ELSE 1 END, name, id LIMIT 1
		`).Scan(&reporterID)
		if errors.Is(err, sql.ErrNoRows) {
			return WhatsAppReply{}, ErrWhatsAppDeskUnavailable
		}
		if err != nil {
			return WhatsAppReply{}, err
		}
		if err := insertIntakeTask(ctx, tx, reporterID, "whatsapp", *need); err != nil {
			return WhatsAppReply{}, err
		}
		result.TaskID = &need.ID
	}
	raw, err := json.Marshal(next.Pending)
	if err != nil {
		return WhatsAppReply{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE intake_sessions SET step=$2,pending_payload=$3::jsonb,last_inbound_at=now()
		WHERE phone_number=$1
	`, inbound.From, next.Step, string(raw)); err != nil {
		return WhatsAppReply{}, err
	}
	if err := insertWhatsAppMessage(ctx, tx, inbound.From, "incoming", inbound.From, inbound.Body, inbound.MediaURL); err != nil {
		return WhatsAppReply{}, err
	}
	if err := insertWhatsAppMessage(ctx, tx, inbound.From, "outgoing", inbound.To, reply, ""); err != nil {
		return WhatsAppReply{}, err
	}
	if inbound.MessageSID != "" {
		if _, err := tx.ExecContext(ctx, "UPDATE whatsapp_deliveries SET reply=$2,task_id=$3 WHERE message_sid=$1",
			inbound.MessageSID, reply, result.TaskID); err != nil {
			return WhatsAppReply{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return WhatsAppReply{}, err
	}
	return result, nil
}

func claimWhatsAppDelivery(ctx context.Context, tx *sql.Tx, inbound whatsapp.Inbound) (WhatsAppReply, bool, error) {
	result, err := tx.ExecContext(ctx, `
		INSERT INTO whatsapp_deliveries (message_sid,phone_number)
		VALUES ($1,$2) ON CONFLICT (message_sid) DO NOTHING
	`, inbound.MessageSID, inbound.From)
	if err != nil {
		return WhatsAppReply{}, false, err
	}
	inserted, err := result.RowsAffected()
	if err != nil || inserted != 0 {
		return WhatsAppReply{}, false, err
	}
	var previous WhatsAppReply
	var phone string
	err = tx.QueryRowContext(ctx, `
		SELECT phone_number,reply,task_id FROM whatsapp_deliveries WHERE message_sid=$1
	`, inbound.MessageSID).Scan(&phone, &previous.Reply, &previous.TaskID)
	if err != nil {
		return WhatsAppReply{}, false, err
	}
	if phone != inbound.From {
		return WhatsAppReply{}, false, ErrWhatsAppDeliveryConflict
	}
	return previous, true, nil
}

func insertWhatsAppMessage(ctx context.Context, tx *sql.Tx, phone, direction, sender, body, mediaURL string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO messages (id,phone_number,direction,from_user,body,media_url,timestamp)
		VALUES ($1,$2,$3,$4,$5,NULLIF($6,''),now())
	`, values.CreateID("message"), phone, direction, sender, body, mediaURL)
	if err != nil {
		return fmt.Errorf("store WhatsApp %s message: %w", direction, err)
	}
	return nil
}
