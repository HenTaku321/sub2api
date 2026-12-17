-- Keep legacy rows nullable. HTTP 200 alone cannot distinguish a recovered
-- request from a terminal stream error or an interrupted retry.
ALTER TABLE ops_error_logs ADD COLUMN IF NOT EXISTS request_outcome TEXT;
