package repository

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/daniei-chen/zhijing-gateway/internal/service"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestPasskeyStepUpGrantIsSeparateAndExpires(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := NewStepUpCache(client)
	ctx := context.Background()
	const userID int64 = 7
	const sessionID = "verified-browser"

	require.NoError(t, cache.SetPasswordGrant(ctx, userID, sessionID, 15*time.Minute))
	verify := func(userID int64, sessionID string, expected bool) {
		t.Helper()
		granted, err := cache.HasPasskeyStepUpGrant(ctx, userID, sessionID)
		require.NoError(t, err)
		require.Equal(t, expected, granted)
	}
	verify(userID, sessionID, false)

	require.NoError(t, cache.SetPasskeyStepUpGrant(ctx, userID, sessionID, time.Minute))
	verify(userID, sessionID, true)
	verify(userID+1, sessionID, false)
	verify(userID, "other-browser", false)

	server.FastForward(time.Minute)
	verify(userID, sessionID, false)
	passwordGrant, err := cache.HasPasswordGrant(ctx, userID, sessionID)
	require.NoError(t, err)
	require.True(t, passwordGrant)
}

type verificationUserRepo struct {
	service.UserRepository
	user *service.User
}

func (r verificationUserRepo) GetByID(context.Context, int64) (*service.User, error) {
	return r.user, nil
}

func TestPasswordStepUpRequiresCurrentCredentialsAndBindsItsGrant(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	user := &service.User{ID: 7, Status: service.StatusActive}
	require.NoError(t, user.SetPassword("account password"))
	cache := NewStepUpCache(client)
	verification := service.NewStepUpService(verificationUserRepo{user: user}, cache, nil)
	ctx := context.Background()

	_, err := verification.VerifyPasswordStepUp(ctx, user.ID, "", "account password")
	require.Error(t, err)
	for i := 0; i < 5; i++ {
		_, err = verification.VerifyPasswordStepUp(ctx, user.ID, "verified", "incorrect")
		require.Error(t, err)
	}
	_, err = verification.VerifyPasswordStepUp(ctx, user.ID, "verified", "account password")
	require.ErrorContains(t, err, "Too many attempts")

	server.FastForward(15 * time.Minute)
	ttl, err := verification.VerifyPasswordStepUp(ctx, user.ID, "verified", "account password")
	require.NoError(t, err)
	require.Equal(t, service.StepUpGrantTTL, ttl)
	for _, session := range []string{"verified", "different"} {
		granted, err := verification.HasStepUpGrant(ctx, user.ID, session)
		require.NoError(t, err)
		require.Equal(t, session == "verified", granted)
	}
	granted, err := verification.HasPasskeyStepUpGrant(ctx, user.ID, "verified")
	require.NoError(t, err)
	require.False(t, granted)

	user.PasskeyRequired = true
	_, err = verification.VerifyPasswordStepUp(ctx, user.ID, "another", "account password")
	require.ErrorIs(t, err, service.ErrPasskeyLoginRequired)
}
