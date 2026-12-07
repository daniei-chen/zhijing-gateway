package handler

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/daniei-chen/zhijing-gateway/internal/pkg/logger"
	"github.com/daniei-chen/zhijing-gateway/internal/service"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestSameAccountRetryLogLimitMatchesRetryBudget(t *testing.T) {
	t.Run("deadline-bound budget", func(t *testing.T) {
		failoverErr := &service.UpstreamFailoverError{
			RetryableOnSameAccount:   true,
			SameAccountRetryDeadline: time.Now().Add(2 * time.Minute),
		}

		require.Equal(t, -1, sameAccountRetryLogLimit(failoverErr, maxSameAccountRetries))
		require.True(t, sameAccountRetryAllowed(failoverErr, 80, maxSameAccountRetries))
		require.Greater(t, sameAccountRetryBudgetRemaining(failoverErr), time.Minute)
	})

	t.Run("error-specific count cap", func(t *testing.T) {
		failoverErr := &service.UpstreamFailoverError{
			RetryableOnSameAccount:   true,
			SameAccountRetryDeadline: time.Now().Add(time.Minute),
			SameAccountRetryMax:      1,
		}

		require.Equal(t, 1, sameAccountRetryLogLimit(failoverErr, maxSameAccountRetries))
		require.False(t, sameAccountRetryAllowed(failoverErr, 1, maxSameAccountRetries))
		require.Zero(t, sameAccountRetryBudgetRemaining(failoverErr))
	})

	t.Run("ordinary count budget", func(t *testing.T) {
		failoverErr := &service.UpstreamFailoverError{RetryableOnSameAccount: true}

		require.Equal(t, maxSameAccountRetries, sameAccountRetryLogLimit(failoverErr, maxSameAccountRetries))
		require.Zero(t, sameAccountRetryBudgetRemaining(failoverErr))
	})

	t.Run("disabled count budget", func(t *testing.T) {
		failoverErr := &service.UpstreamFailoverError{
			RetryableOnSameAccount: true,
			SameAccountRetryMax:    1,
		}

		require.Equal(t, 0, sameAccountRetryLogLimit(failoverErr, 0))
	})

	t.Run("nil error", func(t *testing.T) {
		require.Equal(t, maxSameAccountRetries, sameAccountRetryLogLimit(nil, maxSameAccountRetries))
		require.Zero(t, sameAccountRetryBudgetRemaining(nil))
	})

	t.Run("expired window", func(t *testing.T) {
		failoverErr := &service.UpstreamFailoverError{
			RetryableOnSameAccount:   true,
			SameAccountRetryDeadline: time.Now().Add(-time.Second),
		}

		require.Zero(t, sameAccountRetryBudgetRemaining(failoverErr))
		require.False(t, sameAccountRetryAllowed(failoverErr, 0, maxSameAccountRetries))
	})
}

func TestHandleFailoverErrorLogsDeadlineRetryBudget(t *testing.T) {
	core, observed := observer.New(zap.WarnLevel)
	ctx := logger.IntoContext(context.Background(), zap.New(core))
	failoverErr := &service.UpstreamFailoverError{
		StatusCode:               http.StatusTooManyRequests,
		RetryableOnSameAccount:   true,
		SameAccountRetryDeadline: time.Now().Add(time.Minute),
		SameAccountRetryDelay:    time.Nanosecond,
	}
	state := NewFailoverState(3, false)

	action := state.HandleFailoverError(ctx, &mockTempUnscheduler{}, 100, "openai", maxSameAccountRetries, failoverErr)

	require.Equal(t, FailoverContinue, action)
	require.Zero(t, state.SwitchCount)
	entries := observed.FilterMessage("gateway.failover_same_account_retry").All()
	require.Len(t, entries, 1)
	fields := make(map[string]int64, len(entries[0].Context))
	for _, field := range entries[0].Context {
		fields[field.Key] = field.Integer
	}
	require.Equal(t, int64(-1), fields["same_account_retry_max"])
	require.Equal(t, int64(1), fields["same_account_retry_count"])
	require.Greater(t, fields["retry_budget_remaining"], int64(0))
}
