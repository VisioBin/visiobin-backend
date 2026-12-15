-- Migration 007: one FCM token per device (multi-device users).
-- Previously users.fcm_token held a single token, so registering a
-- second device silently replaced the first. The legacy column stays
-- for backward compatibility (last-registered token mirror); the
-- fcm_tokens table is authoritative for sends.
CREATE TABLE IF NOT EXISTS fcm_tokens (
    token      TEXT PRIMARY KEY,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_fcm_tokens_user ON fcm_tokens(user_id);

-- Backfill from the legacy single-token column.
INSERT INTO fcm_tokens (token, user_id)
SELECT fcm_token, id FROM users
WHERE fcm_token IS NOT NULL AND fcm_token <> ''
ON CONFLICT (token) DO NOTHING;
