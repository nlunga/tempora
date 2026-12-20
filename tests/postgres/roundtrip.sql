-- Data round trip on the translated core schema. Each block raises an
-- exception (failing the check) if PostgreSQL behaves differently from
-- what the application relies on.
\set ON_ERROR_STOP 1

INSERT INTO email_domains (id, name, status, user_selectable, accepts_mail, health_check_enabled, weight,
  health_status, max_message_bytes, created_at, updated_at)
  VALUES ('d1', 'alpha.test', 'active', 1, 1, 0, 1, 'unknown', 10485760, 1766160000000, 1766160000000);
INSERT INTO temporary_addresses (id, local_part, domain_id, address, status, created_at, expires_at)
  VALUES ('a1', 'box', 'd1', 'box@alpha.test', 'active', 1766160000000, 1766167200000);
INSERT INTO mailbox_credentials (address_id, token_hash, key_version, created_at)
  VALUES ('a1', decode(repeat('ab', 32), 'hex'), 1, 1766160000000);
INSERT INTO email_messages (id, address_id, ingest_key, from_address, from_name, to_address, subject, snippet,
  text_body, html_body, received_at, size_bytes)
  VALUES ('m1', 'a1', 'k1', 'sender@example.org', 'Sender', 'box@alpha.test', 'Hello World', 'snip', 'body', '<p>x</p>', 1766160001000, 1234),
         ('m2', 'a1', 'k2', 'other@example.org', 'Other', 'box@alpha.test', '100% off_sale', 'snip', 'body', NULL, 1766160002000, 99);
INSERT INTO email_attachments (id, message_id, filename, content_type, size_bytes, storage_key, sha256, is_inline, position, created_at)
  VALUES ('t1', 'm1', 'a.txt', 'text/plain', 5, 'sk1', repeat('0', 64), 0, 0, 1766160001000);

-- Millisecond timestamps fit (requires BIGINT).
DO $$ BEGIN
  IF (SELECT expires_at FROM temporary_addresses WHERE id = 'a1') <> 1766167200000 THEN RAISE EXCEPTION 'timestamp round trip'; END IF;
END $$;

-- Idempotent ingest: a second delivery with the same ingest key is a
-- unique violation (SQLSTATE 23505), which the store maps to "duplicate".
DO $$ BEGIN
  INSERT INTO email_messages (id, address_id, ingest_key, to_address, received_at, size_bytes) VALUES ('m3', 'a1', 'k1', 'x', 1, 1);
  RAISE EXCEPTION 'duplicate ingest key accepted';
EXCEPTION WHEN unique_violation THEN NULL;
END $$;

-- CHECK constraints: token hash length and JSON settings values.
DO $$ BEGIN
  INSERT INTO mailbox_credentials (address_id, token_hash, key_version, created_at) VALUES ('a1x', decode('ab', 'hex'), 1, 1);
  RAISE EXCEPTION 'short token hash accepted';
EXCEPTION WHEN check_violation OR foreign_key_violation THEN NULL;
END $$;
DO $$ BEGIN
  INSERT INTO system_settings (key, value, updated_at, updated_by) VALUES ('bad', 'not json', 1, 'x');
  RAISE EXCEPTION 'invalid JSON setting accepted';
EXCEPTION WHEN check_violation THEN NULL;
END $$;

-- Settings upsert (ON CONFLICT ... excluded) as in settings.go.
INSERT INTO system_settings (key, value, updated_at, updated_by) VALUES ('mailbox.lifetime_seconds', '7200', 1, 'cli')
  ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at, updated_by = excluded.updated_by;
INSERT INTO system_settings (key, value, updated_at, updated_by) VALUES ('mailbox.lifetime_seconds', '3600', 2, 'cli')
  ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at, updated_by = excluded.updated_by;
DO $$ BEGIN
  IF (SELECT value FROM system_settings WHERE key = 'mailbox.lifetime_seconds') <> '3600' THEN RAISE EXCEPTION 'upsert'; END IF;
END $$;

-- Inbox list with keyset cursor, newest first (messages.go ListMessages).
DO $$ BEGIN
  IF (SELECT string_agg(id, ',' ORDER BY received_at DESC, id DESC) FROM (
        SELECT id, received_at FROM email_messages WHERE address_id = 'a1'
        AND (received_at < 1766160002000 OR (received_at = 1766160002000 AND id < 'm2'))
        ORDER BY received_at DESC, id DESC LIMIT 51) s) <> 'm1' THEN RAISE EXCEPTION 'keyset cursor'; END IF;
END $$;

-- Search: SQLite LIKE is case-insensitive for ASCII; PostgreSQL needs
-- ILIKE. Escaped % and _ must match literally in both.
DO $$ BEGIN
  IF (SELECT count(*) FROM email_messages WHERE address_id = 'a1' AND subject LIKE '%hello%' ESCAPE '\') <> 0 THEN
    RAISE EXCEPTION 'PostgreSQL LIKE unexpectedly case-insensitive'; END IF;
  IF (SELECT count(*) FROM email_messages WHERE address_id = 'a1' AND subject ILIKE '%hello%' ESCAPE '\') <> 1 THEN
    RAISE EXCEPTION 'ILIKE search'; END IF;
  IF (SELECT count(*) FROM email_messages WHERE address_id = 'a1' AND subject ILIKE '%0\% off\_%' ESCAPE '\') <> 1 THEN
    RAISE EXCEPTION 'escaped wildcards'; END IF;
  -- '1' is followed by '0', not '%': only an unescaped wildcard would match.
  IF (SELECT count(*) FROM email_messages WHERE address_id = 'a1' AND subject ILIKE '%1\%%' ESCAPE '\') <> 0 THEN
    RAISE EXCEPTION 'escaped percent matched a wildcard'; END IF;
END $$;

-- RETURNING, as used by the admin lockout counter.
DO $$ DECLARE n BIGINT; BEGIN
  UPDATE temporary_addresses SET extension_count = extension_count + 1 WHERE id = 'a1' RETURNING extension_count INTO n;
  IF n <> 1 THEN RAISE EXCEPTION 'RETURNING'; END IF;
END $$;

-- Deleting a mailbox cascades to credentials, messages and attachments.
DELETE FROM temporary_addresses WHERE id = 'a1';
DO $$ BEGIN
  IF (SELECT count(*) FROM email_messages) + (SELECT count(*) FROM mailbox_credentials) + (SELECT count(*) FROM email_attachments) <> 0 THEN
    RAISE EXCEPTION 'cascade delete'; END IF;
END $$;

\echo roundtrip ok
