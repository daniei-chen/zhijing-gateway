//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/daniei-chen/zhijing-gateway/internal/service"
	"github.com/daniei-chen/zhijing-gateway/migrations"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/stretchr/testify/require"
)

func newPasskeyRequiredUser(t *testing.T, ctx context.Context, name string) (int64, service.PasskeyRepository) {
	t.Helper()
	user, err := integrationEntClient.User.Create().
		SetEmail(name + "@example.test").
		SetPasswordHash("hash").
		SetPasskeyRequired(true).
		SetTokenVersion(4).
		Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(context.Background(), "DELETE FROM users WHERE id = $1", user.ID)
		require.NoError(t, err)
	})
	repo := NewPasskeyRepository(integrationDB)
	_, err = repo.EnsureUserHandle(ctx, user.ID, []byte(name))
	require.NoError(t, err)
	return user.ID, repo
}

func createTestPasskey(t *testing.T, ctx context.Context, repo service.PasskeyRepository, userID int64, name string, required bool) *service.PasskeyCredentialRecord {
	t.Helper()
	credential, err := repo.Create(ctx, &service.PasskeyCredentialRecord{
		UserID:                  userID,
		Name:                    name,
		Credential:              webauthn.Credential{ID: []byte(name)},
		ExpectedPasskeyRequired: required,
	})
	require.NoError(t, err)
	return credential
}

func TestRequiredPasskeyAccountKeepsAtLeastOneCredential(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	userID, repo := newPasskeyRequiredUser(t, ctx, "passkey-required-user")
	first := createTestPasskey(t, ctx, repo, userID, "required-primary", true)

	_, err := repo.Create(ctx, &service.PasskeyCredentialRecord{
		UserID:     userID,
		Credential: webauthn.Credential{ID: []byte("retirement-stale-enrollment")},
	})
	require.ErrorIs(t, err, service.ErrPasskeyManagementProof)
	require.ErrorIs(t, repo.Delete(ctx, userID, first.ID, false), service.ErrPasskeyManagementProof)
	require.ErrorIs(t, repo.Delete(ctx, userID, first.ID, true), service.ErrPasskeyLastRequired)
	second := createTestPasskey(t, ctx, repo, userID, "retirement-backup", true)
	require.NoError(t, repo.Delete(ctx, userID, first.ID, true))
	require.ErrorIs(t, repo.Delete(ctx, userID, first.ID, true), service.ErrPasskeyNotFound)
	require.ErrorIs(t, repo.Delete(ctx, userID, second.ID, true), service.ErrPasskeyLastRequired)
	remaining, err := repo.ListByUserID(ctx, userID)
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	require.Equal(t, second.ID, remaining[0].ID)
}

func TestRetireAuthenticatorAppMigrationPreservesExistingCredentials(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	var legacyID, passkeyID int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO users (email, password_hash, totp_enabled, totp_secret_encrypted, totp_enabled_at)
		VALUES ('legacy-app@example.test', 'existing-password', TRUE, 'previous-secret', NOW())
		RETURNING id`).Scan(&legacyID)
	require.NoError(t, err)
	err = tx.QueryRowContext(ctx, `
		INSERT INTO users (email, password_hash, passkey_required)
		VALUES ('existing-passkey@example.test', 'existing-password', TRUE)
		RETURNING id`).Scan(&passkeyID)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, "INSERT INTO settings (key, value) VALUES ('totp_enabled', 'true') ON CONFLICT (key) DO UPDATE SET value = 'true'")
	require.NoError(t, err)
	migration, err := migrations.FS.ReadFile("255_retire_authenticator_app.sql")
	require.NoError(t, err)
	for i := 0; i < 2; i++ {
		_, err = tx.ExecContext(ctx, string(migration))
		require.NoError(t, err)
	}

	var enabled, hasTimestamp, requiresPasskey bool
	var password, formerSecret, setting string
	err = tx.QueryRowContext(ctx, `
		SELECT totp_enabled, totp_enabled_at IS NOT NULL, password_hash, totp_secret_encrypted, passkey_required
		FROM users WHERE id = $1`, legacyID).Scan(&enabled, &hasTimestamp, &password, &formerSecret, &requiresPasskey)
	require.NoError(t, err)
	require.False(t, enabled)
	require.False(t, hasTimestamp)
	require.False(t, requiresPasskey)
	require.Equal(t, "existing-password", password)
	require.Equal(t, "previous-secret", formerSecret)

	err = tx.QueryRowContext(ctx, "SELECT passkey_required FROM users WHERE id = $1", passkeyID).Scan(&requiresPasskey)
	require.NoError(t, err)
	require.True(t, requiresPasskey)
	err = tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = 'totp_enabled'").Scan(&setting)
	require.NoError(t, err)
	require.Equal(t, "false", setting)
}
