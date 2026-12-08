-- Independent of usage_logs: failed requests and retries consume traffic too.
CREATE TABLE IF NOT EXISTS traffic_metadata (
 id SMALLINT PRIMARY KEY CHECK (id = 1),
 started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 timezone TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS traffic_instances (
 instance_id UUID PRIMARY KEY,
 updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 stopped BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE TABLE IF NOT EXISTS traffic_daily (
 bucket_date DATE NOT NULL,
 instance_id UUID NOT NULL,
 account_id BIGINT NOT NULL CHECK (account_id >= 0),
 client_received_bytes BIGINT NOT NULL DEFAULT 0 CHECK (client_received_bytes >= 0),
 client_sent_bytes BIGINT NOT NULL DEFAULT 0 CHECK (client_sent_bytes >= 0),
 upstream_received_bytes BIGINT NOT NULL DEFAULT 0 CHECK (upstream_received_bytes >= 0),
 upstream_sent_bytes BIGINT NOT NULL DEFAULT 0 CHECK (upstream_sent_bytes >= 0),
 PRIMARY KEY (bucket_date, instance_id, account_id)
);
-- Deliberately no cascading account foreign key: deleted accounts keep history.
CREATE INDEX IF NOT EXISTS traffic_daily_account_date_idx ON traffic_daily (account_id, bucket_date);
