-- Retire the authenticator app for existing accounts. Preserve the legacy
-- columns for older binaries during rollout and preserve passkey login policy.
UPDATE users
SET totp_enabled = FALSE,
    totp_enabled_at = NULL
WHERE totp_enabled OR totp_enabled_at IS NOT NULL;

UPDATE settings
SET value = 'false'
WHERE key = 'totp_enabled' AND value <> 'false';
