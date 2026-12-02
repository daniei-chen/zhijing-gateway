package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/daniei-chen/zhijing-gateway/internal/middleware"
	"github.com/daniei-chen/zhijing-gateway/internal/service"
	"github.com/redis/go-redis/v9"
)

type stepUpCache struct {
	rdb     *redis.Client
	limiter *middleware.RateLimiter
}

func NewStepUpCache(rdb *redis.Client) service.StepUpCache {
	return &stepUpCache{rdb: rdb, limiter: middleware.NewRateLimiter(rdb)}
}

func passwordAttemptsKey(userID int64) string {
	return fmt.Sprintf("stepup:password:attempts:%d", userID)
}

func (c *stepUpCache) AllowPasswordAttempt(ctx context.Context, userID int64, limit int, window time.Duration) (bool, error) {
	result, err := c.limiter.Allow(ctx, passwordAttemptsKey(userID), limit, window)
	return result.Allowed, err
}

func (c *stepUpCache) ClearPasswordAttempts(ctx context.Context, userID int64) error {
	return c.limiter.Reset(ctx, passwordAttemptsKey(userID))
}

func passwordGrantKey(userID int64, sessionID string) string {
	return fmt.Sprintf("stepup:password:grant:%d:%s", userID, sessionID)
}

func (c *stepUpCache) SetPasswordGrant(ctx context.Context, userID int64, sessionID string, ttl time.Duration) error {
	return c.rdb.Set(ctx, passwordGrantKey(userID, sessionID), "1", ttl).Err()
}

func (c *stepUpCache) HasPasswordGrant(ctx context.Context, userID int64, sessionID string) (bool, error) {
	count, err := c.rdb.Exists(ctx, passwordGrantKey(userID, sessionID)).Result()
	return count == 1, err
}

func passkeyStepUpKey(userID int64, sessionID string) string {
	return fmt.Sprintf("passkey:stepup:%d:%s", userID, sessionID)
}

func (c *stepUpCache) SetPasskeyStepUpGrant(ctx context.Context, userID int64, sessionID string, ttl time.Duration) error {
	return c.rdb.Set(ctx, passkeyStepUpKey(userID, sessionID), "1", ttl).Err()
}

func (c *stepUpCache) HasPasskeyStepUpGrant(ctx context.Context, userID int64, sessionID string) (bool, error) {
	count, err := c.rdb.Exists(ctx, passkeyStepUpKey(userID, sessionID)).Result()
	return count == 1, err
}
