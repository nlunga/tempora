-- Real email ingestion: track attachments dropped by size/count limits, and
-- keep attachments in the order they appear in the message.

-- +goose Up
ALTER TABLE email_messages ADD COLUMN omitted_attachments INTEGER NOT NULL DEFAULT 0 CHECK (omitted_attachments >= 0);
ALTER TABLE email_attachments ADD COLUMN position INTEGER NOT NULL DEFAULT 0 CHECK (position >= 0);

-- +goose Down
ALTER TABLE email_attachments DROP COLUMN position;
ALTER TABLE email_messages DROP COLUMN omitted_attachments;
