//go:build unit

package handler

import (
	"bytes"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIGatewayHandlerResponses_ExpiredRetryWindowsPreserveUpstreamError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := &preContentFailoverUpstream{respond: func(_ int) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     http.Header{"Content-Type": []string{"application/json"}, "Retry-After": []string{"8"}},
			Body:       io.NopCloser(bytes.NewBufferString(`{"error":{"type":"rate_limit_error","code":"rate_limit_exceeded","message":"Concurrency limit exceeded for account, please retry later"}}`)),
		}, nil
	}}
	handler := newOpenAIResponsesFailoverTestHandler(t, upstream)
	synctest.Test(t, func(t *testing.T) {
		c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
		started := time.Now()

		handler.Responses(c)

		require.Equal(t, http.StatusTooManyRequests, rec.Code)
		require.Equal(t, "rate_limit_error", gjson.GetBytes(rec.Body.Bytes(), "error.type").String())
		require.Equal(t, 4*time.Minute, time.Since(started), "each account retains its existing two-minute retry window")
		wantAccounts := make([]int64, 0, 30)
		for _, id := range []int64{1, 2} {
			for range 15 {
				wantAccounts = append(wantAccounts, id)
			}
		}
		require.Equal(t, wantAccounts, upstream.hits, "an expired window must not send another upstream request")
	})
}
