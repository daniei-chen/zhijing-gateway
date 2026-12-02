package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMigratedAccountRejectsLegacySessionIssuance(t *testing.T) {
	ctx := context.Background()
	svc := &AuthService{}
	user := &User{ID: 1, Status: StatusActive, PasskeyRequired: true}

	access, err := svc.GenerateToken(ctx, user)
	require.ErrorIs(t, err, ErrPasskeyLoginRequired)
	require.Empty(t, access)

	pair, err := svc.GenerateTokenPair(ctx, user, "")
	require.ErrorIs(t, err, ErrPasskeyLoginRequired)
	require.Nil(t, pair)

	// Verified passkey issuance gets as far as the normal cache requirement.
	pair, err = svc.GeneratePasskeyTokenPair(ctx, user)
	require.ErrorIs(t, err, ErrServiceUnavailable)
	require.Nil(t, pair)
}
