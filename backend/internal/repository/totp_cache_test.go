package repository

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestPasskeyStepUpGrantIsSeparateAndExpires(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := &TotpCache{rdb: client}
	ctx := context.Background()
	const userID int64 = 7
	const sessionID = "browser-with-legacy-grant"

	require.NoError(t, cache.SetStepUpGrant(ctx, userID, sessionID, 15*time.Minute))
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
	legacyGrant, err := cache.HasStepUpGrant(ctx, userID, sessionID)
	require.NoError(t, err)
	require.True(t, legacyGrant)
}
