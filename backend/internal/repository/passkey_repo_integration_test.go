//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/daniei-chen/zhijing-gateway/internal/service"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/stretchr/testify/require"
)

const testEncryptedTOTP = "encrypted-test-secret"

func newPasskeyRetirementUser(t *testing.T, ctx context.Context, name string) (int64, service.PasskeyRepository) {
	t.Helper()
	user, err := integrationEntClient.User.Create().
		SetEmail(name + "@example.test").
		SetPasswordHash("hash").
		SetTotpEnabled(true).
		SetTotpEnabledAt(time.Now()).
		SetTotpSecretEncrypted(testEncryptedTOTP).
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

func createRetirementPasskey(t *testing.T, ctx context.Context, repo service.PasskeyRepository, userID int64, name string, required bool) *service.PasskeyCredentialRecord {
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

func TestPasskeyRetiresTOTPAndRequiresRemainingCredential(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	userID, repo := newPasskeyRetirementUser(t, ctx, "passkey-retirement-user")
	first := createRetirementPasskey(t, ctx, repo, userID, "retirement-primary", false)

	require.ErrorIs(t, repo.MigrateTotp(ctx, userID, "stale-encrypted-secret", first.Credential.ID), service.ErrPasskeyVerify)
	require.ErrorIs(t, repo.MigrateTotp(ctx, userID, testEncryptedTOTP, []byte("unknown")), service.ErrPasskeyVerify)
	unchanged, err := integrationEntClient.User.Get(ctx, userID)
	require.NoError(t, err)
	require.False(t, unchanged.PasskeyRequired)
	require.True(t, unchanged.TotpEnabled)
	require.EqualValues(t, 4, unchanged.TokenVersion)

	require.NoError(t, repo.MigrateTotp(ctx, userID, testEncryptedTOTP, first.Credential.ID))
	require.ErrorIs(t, repo.MigrateTotp(ctx, userID, testEncryptedTOTP, first.Credential.ID), service.ErrPasskeyVerify)
	users := NewUserRepository(integrationEntClient, integrationDB)
	retired, err := users.GetByID(ctx, userID)
	require.NoError(t, err)
	require.True(t, retired.PasskeyRequired)
	require.False(t, retired.TotpEnabled)
	require.Nil(t, retired.TotpEnabledAt)
	require.Nil(t, retired.TotpSecretEncrypted)
	require.EqualValues(t, 5, retired.TokenVersion)

	// An older instance cannot finish a pending enrollment after retirement.
	_, err = integrationDB.ExecContext(ctx, "UPDATE users SET totp_secret_encrypted = $2 WHERE id = $1", userID, testEncryptedTOTP)
	require.ErrorContains(t, err, "users_passkey_replaces_totp_check")

	_, err = repo.Create(ctx, &service.PasskeyCredentialRecord{
		UserID:     userID,
		Credential: webauthn.Credential{ID: []byte("retirement-stale-enrollment")},
	})
	require.ErrorIs(t, err, service.ErrPasskeyManagementProof)
	require.ErrorIs(t, repo.Delete(ctx, userID, first.ID, false), service.ErrPasskeyManagementProof)
	require.ErrorIs(t, repo.Delete(ctx, userID, first.ID, true), service.ErrPasskeyLastRequired)
	second := createRetirementPasskey(t, ctx, repo, userID, "retirement-backup", true)
	require.NoError(t, repo.Delete(ctx, userID, first.ID, true))
	require.ErrorIs(t, repo.Delete(ctx, userID, first.ID, true), service.ErrPasskeyNotFound)
	require.ErrorIs(t, repo.Delete(ctx, userID, second.ID, true), service.ErrPasskeyLastRequired)
	remaining, err := repo.ListByUserID(ctx, userID)
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	require.Equal(t, second.ID, remaining[0].ID)
}

func TestPasskeyRetirementAndLastDeletionSerialize(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	userID, repo := newPasskeyRetirementUser(t, ctx, "passkey-retirement-race")
	key := createRetirementPasskey(t, ctx, repo, userID, "retirement-racing-key", false)
	start := make(chan struct{})
	migrated := make(chan error, 1)
	deleted := make(chan error, 1)
	go func() {
		<-start
		migrated <- repo.MigrateTotp(ctx, userID, testEncryptedTOTP, key.Credential.ID)
	}()
	go func() {
		<-start
		deleted <- repo.Delete(ctx, userID, key.ID, false)
	}()
	close(start)
	migrationErr, deletionErr := <-migrated, <-deleted
	user, err := integrationEntClient.User.Get(ctx, userID)
	require.NoError(t, err)
	keys, err := repo.ListByUserID(ctx, userID)
	require.NoError(t, err)
	if migrationErr == nil {
		require.ErrorIs(t, deletionErr, service.ErrPasskeyManagementProof)
		require.True(t, user.PasskeyRequired)
		require.False(t, user.TotpEnabled)
		require.Len(t, keys, 1)
	} else {
		require.ErrorIs(t, migrationErr, service.ErrPasskeyVerify)
		require.NoError(t, deletionErr)
		require.False(t, user.PasskeyRequired)
		require.True(t, user.TotpEnabled)
		require.Empty(t, keys)
	}
}
