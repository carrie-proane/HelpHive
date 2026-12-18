-- A receipt is written in the same transaction as the conversation and task.
-- Repeated provider message IDs retrieve the original reply.
CREATE TABLE IF NOT EXISTS whatsapp_deliveries (
  message_sid VARCHAR(255) PRIMARY KEY,
  phone_number VARCHAR(255) NOT NULL,
  reply TEXT NOT NULL DEFAULT '',
  task_id VARCHAR(255) REFERENCES tasks(id) ON DELETE SET NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- The legacy local intake accepted both raw phone numbers and WhatsApp
-- addresses. Retain an existing conversation under the canonical address.
UPDATE intake_sessions AS legacy
SET phone_number = 'whatsapp:' || legacy.phone_number
WHERE legacy.phone_number ~ '^\+[1-9][0-9]{1,14}$'
  AND NOT EXISTS (
    SELECT 1 FROM intake_sessions AS canonical
    WHERE canonical.phone_number = 'whatsapp:' || legacy.phone_number
  );
