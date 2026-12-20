-- +goose Up
-- The admin overview and the alert checks count recent mailboxes and
-- messages and sum stored message sizes. Without these indexes each refresh
-- scanned both tables, and summing size_bytes read every row past the
-- message bodies (Phase 11, 20,000 mailboxes and 60,000 messages: the
-- overview count query took 87-146 ms, 3.7-6.8 ms with the indexes).
CREATE INDEX email_messages_received ON email_messages (received_at, size_bytes);
CREATE INDEX temporary_addresses_created ON temporary_addresses (created_at);

-- +goose Down
DROP INDEX temporary_addresses_created;
DROP INDEX email_messages_received;
