-- NULL means historical/unknown, never proof of missing pricing.
ALTER TABLE usage_logs ADD COLUMN IF NOT EXISTS billing_context jsonb;

CREATE TABLE IF NOT EXISTS usage_reprice_tasks (
    id bigserial PRIMARY KEY,
    group_id bigint NOT NULL,
    actor_id bigint NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL DEFAULT now() + interval '15 minutes',
    confirmed_at timestamptz,
    cancelled_by bigint,
    filters jsonb NOT NULL,
    price_hash text NOT NULL,
    status text NOT NULL DEFAULT 'preview',
    total integer NOT NULL DEFAULT 0,
    applied integer NOT NULL DEFAULT 0,
    skipped integer NOT NULL DEFAULT 0,
    amount numeric(28,8) NOT NULL DEFAULT 0,
    attempts integer NOT NULL DEFAULT 0,
    next_run timestamptz NOT NULL DEFAULT now(),
    error_code text NOT NULL DEFAULT '',
    refresh_pending boolean NOT NULL DEFAULT false,
    refresh_after timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS usage_reprice_group_tasks ON usage_reprice_tasks(group_id,id DESC);
CREATE INDEX IF NOT EXISTS usage_reprice_pending ON usage_reprice_tasks(next_run) WHERE status IN ('queued','running');
CREATE INDEX IF NOT EXISTS usage_reprice_refresh ON usage_reprice_tasks(refresh_after) WHERE refresh_pending;
CREATE INDEX IF NOT EXISTS usage_reprice_expiry ON usage_reprice_tasks(expires_at) WHERE status='preview';

-- The server owns snapshots and all prices. Confirmation supplies only usage IDs.
CREATE TABLE IF NOT EXISTS usage_reprice_items (
    task_id bigint NOT NULL REFERENCES usage_reprice_tasks(id) ON DELETE CASCADE,
    usage_log_id bigint NOT NULL,
    user_id bigint NOT NULL,
    snapshot jsonb NOT NULL,
    status text NOT NULL DEFAULT 'preview',
    reason text NOT NULL DEFAULT '',
    PRIMARY KEY (task_id,usage_log_id)
);
CREATE INDEX IF NOT EXISTS usage_reprice_work ON usage_reprice_items(task_id,user_id,usage_log_id) WHERE status='pending';

-- Keep the original billing dedup fingerprint intact, including after log cleanup.
CREATE TABLE IF NOT EXISTS usage_reprice_ledger (
    usage_log_id bigint PRIMARY KEY,
    request_id text NOT NULL,
    api_key_id bigint NOT NULL,
    task_id bigint NOT NULL REFERENCES usage_reprice_tasks(id),
    user_id bigint NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    amount numeric(28,8) NOT NULL CHECK (amount > 0),
    balance_after numeric,
    cache_synced boolean NOT NULL DEFAULT false,
    effects jsonb NOT NULL,
    UNIQUE (request_id,api_key_id)
);
CREATE INDEX IF NOT EXISTS usage_reprice_unsynced ON usage_reprice_ledger(usage_log_id) WHERE NOT cache_synced;
CREATE INDEX IF NOT EXISTS usage_reprice_ledger_task ON usage_reprice_ledger(task_id);

-- Redis flushes absolute real-time counters. Historical adjustments stay separate.
CREATE TABLE IF NOT EXISTS usage_reprice_platform (
    quota_id bigint NOT NULL REFERENCES user_platform_quotas(id) ON DELETE CASCADE,
    period text NOT NULL,
    window_start timestamptz NOT NULL,
    amount numeric(28,8) NOT NULL,
    PRIMARY KEY (quota_id,period,window_start)
);
