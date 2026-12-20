# Database relationships

The core database (owned by tempora-api). Identifiers are random text;
timestamps are Unix milliseconds. Deleting a mailbox cascades to its
credential, messages and attachments.

```mermaid
erDiagram
  email_domains ||--o{ temporary_addresses : "receives for"
  email_domains ||--o{ domain_health_events : "health history"
  temporary_addresses ||--|| mailbox_credentials : "access hash"
  temporary_addresses ||--o{ email_messages : "inbox"
  email_messages ||--o{ email_attachments : "files"
  admin_users ||--o{ admin_sessions : "signed in"

  email_domains {
    TEXT id PK
    TEXT name UK
    TEXT status
    INTEGER accepts_mail
    TEXT health_status
  }
  temporary_addresses {
    TEXT id PK
    TEXT domain_id FK
    TEXT address UK
    TEXT status
    INTEGER expires_at
  }
  mailbox_credentials {
    TEXT address_id PK
    BLOB token_hash
    INTEGER key_version
  }
  email_messages {
    TEXT id PK
    TEXT address_id FK
    TEXT ingest_key
    INTEGER received_at
    INTEGER size_bytes
  }
  email_attachments {
    TEXT id PK
    TEXT message_id FK
    TEXT storage_key
    INTEGER size_bytes
  }
  domain_health_events {
    TEXT id PK
    TEXT domain_id FK
    TEXT status
  }
  admin_users {
    TEXT id PK
    TEXT username UK
    TEXT role
  }
  admin_sessions {
    TEXT id PK
    TEXT user_id FK
    INTEGER expires_at
  }
  system_settings {
    TEXT key PK
    TEXT value
  }
  administrative_audit_events {
    TEXT id PK
    TEXT actor
    TEXT action
  }
```

The mailer's queue database is separate: one table, `ingest_jobs`, one
row per message and recipient (see [message-processing.md](message-processing.md)).
