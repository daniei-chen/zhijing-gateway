ALTER TABLE users
    ADD COLUMN passkey_required BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN token_version BIGINT NOT NULL DEFAULT 0,
    ADD CONSTRAINT users_passkey_replaces_totp_check
        CHECK (NOT passkey_required OR (
            NOT totp_enabled AND totp_secret_encrypted IS NULL AND totp_enabled_at IS NULL
        ));
