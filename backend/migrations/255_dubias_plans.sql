-- Diagnostic runs are independent of account health checks and recovery.
CREATE TABLE IF NOT EXISTS dubias_plans (
    id BIGSERIAL PRIMARY KEY,
    account_id BIGINT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    model_id VARCHAR(160) NOT NULL,
    cron_expression VARCHAR(100) NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT true,
    use_codex BOOLEAN NOT NULL DEFAULT true,
    fingerprint_warmup BOOLEAN NOT NULL DEFAULT false,
    fingerprint_concurrent BOOLEAN NOT NULL DEFAULT false,
    max_results INTEGER NOT NULL DEFAULT 100 CHECK (max_results BETWEEN 1 AND 1000),
    next_run_at TIMESTAMPTZ NOT NULL,
    queued_at TIMESTAMPTZ,
    lease_until TIMESTAMPTZ,
    lease_id UUID,
    latest JSONB,
    last_scored JSONB,
    UNIQUE (account_id, model_id)
);
CREATE INDEX IF NOT EXISTS dubias_due ON dubias_plans(next_run_at) WHERE enabled;
CREATE TABLE IF NOT EXISTS dubias_results (
    id BIGSERIAL PRIMARY KEY,
    plan_id BIGINT NOT NULL REFERENCES dubias_plans(id) ON DELETE CASCADE,
    result JSONB NOT NULL
);
CREATE INDEX IF NOT EXISTS dubias_history ON dubias_results(plan_id, id DESC);
