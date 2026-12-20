-- +goose Up
-- Claim orders due jobs by (next_attempt_at, id). With the index ending at
-- next_attempt_at, SQLite sorted every due job on each claim; with id in the
-- index it reads the first one. With 5,000 due jobs, a claim took 1.2 ms
-- before and 85 us after (BenchmarkClaimBacklog, Phase 11).
DROP INDEX ingest_jobs_due;
CREATE INDEX ingest_jobs_due ON ingest_jobs (state, next_attempt_at, id);

-- +goose Down
DROP INDEX ingest_jobs_due;
CREATE INDEX ingest_jobs_due ON ingest_jobs (state, next_attempt_at);
