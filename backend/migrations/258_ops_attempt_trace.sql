-- Independent of caller-controlled request IDs. Legacy rows stay nullable.
ALTER TABLE ops_error_logs ADD COLUMN IF NOT EXISTS attempt_trace_id uuid;
