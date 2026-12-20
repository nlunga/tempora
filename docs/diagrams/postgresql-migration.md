# PostgreSQL migration approach

The planned path from SQLite to PostgreSQL for the core database. **Not
done:** PostgreSQL is not supported today. The procedure is in
[POSTGRESQL_MIGRATION.md](../POSTGRESQL_MIGRATION.md).

```mermaid
flowchart TB
  S1["1. Schema: PostgreSQL migrations + PostgreSQL store,<br/>store and end-to-end tests on PostgreSQL"]
  S2["2. Stop api and mailer<br/>(Postfix answers 4xx, senders retry)"]
  S3["3. Final SQLite backup"]
  S4["4. Import tables in foreign-key order"]
  S5{"5. Validate:<br/>row counts, sizes, mailbox IDs"}
  S6["6. Create indexes, ANALYZE"]
  S7["7. Configure the connection secret"]
  S8["8. Start api, check /ready, smoke test,<br/>start mailer"]
  S9["9. Monitor; switch backups to pg_dump"]
  RB["Roll back: start the previous release<br/>on the untouched SQLite file"]
  S1 --> S2 --> S3 --> S4 --> S5
  S5 -- ok --> S6 --> S7 --> S8 --> S9
  S5 -- mismatch --> RB
  S8 -- fails --> RB
```
