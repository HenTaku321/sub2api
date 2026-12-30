-- NULL keeps existing fingerprint plans; an empty string is the built-in scene.
ALTER TABLE dubias_plans ADD COLUMN IF NOT EXISTS effect_prompt TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS dubias_account_model_kind
    ON dubias_plans (account_id, model_id, (effect_prompt IS NOT NULL));
ALTER TABLE dubias_plans DROP CONSTRAINT IF EXISTS dubias_plans_account_id_model_id_key;
