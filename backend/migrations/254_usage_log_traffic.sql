-- Payload counters share the existing usage row and its retention policy.
-- NULL means not recorded; do not backfill historical requests with zero.
-- No defaults, indexes or validated CHECK constraints: keep this upgrade from
-- rewriting or scanning the existing usage history. Counters reject n <= 0.
ALTER TABLE usage_logs
 ADD COLUMN IF NOT EXISTS client_received_bytes BIGINT,
 ADD COLUMN IF NOT EXISTS client_sent_bytes BIGINT,
 ADD COLUMN IF NOT EXISTS upstream_received_bytes BIGINT,
 ADD COLUMN IF NOT EXISTS upstream_sent_bytes BIGINT;
