//go:build unit

package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 取证 openai_gateway_messages_anthropic_native.go 里 claudeUsageToOpenAIUsage 的
// 接线：原生 Messages 上游返回的缓存创建聚合值与 5m/1h 明细必须一路带到
// OpenAIForwardResult，并原样进 usage_log。删掉该函数里 InputTokens 合并、
// CacheCreationInputTokens、CacheCreation5mTokens、CacheCreation1hTokens 任一行，
// 下面这些断言就会红。
func TestNativeAnthropicRouteCarriesCacheCreationSplit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		uncachedInput = 10
		aggregate     = 50
		ttl5m         = 20
		ttl1h         = 30
	)
	newline := string(rune(10))
	cacheUsage := fmt.Sprintf(`"input_tokens":%d,"output_tokens":2,"cache_read_input_tokens":7,`+
		`"cache_creation_input_tokens":%d,`+
		`"cache_creation":{"ephemeral_5m_input_tokens":%d,"ephemeral_1h_input_tokens":%d}`,
		uncachedInput, aggregate, ttl5m, ttl1h)
	message := `{"id":"msg_native_cache","type":"message","role":"assistant","model":"k3","content":[],"usage":{` + cacheUsage + `}}`
	ssePayload := strings.Join([]string{
		"event: message_start",
		`data: {"type":"message_start","message":` + message + `}`,
		"",
		"event: message_delta",
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
		"",
		"event: message_stop",
		`data: {"type":"message_stop"}`,
		"",
		"",
	}, newline)

	for _, route := range []string{"messages", "chat", "responses"} {
		for _, stream := range []bool{false, true} {
			if route != "messages" && !stream {
				continue
			}
			t.Run(fmt.Sprintf("%s/stream=%t", route, stream), func(t *testing.T) {
				payload, contentType := ssePayload, "text/event-stream"
				body := []byte(fmt.Sprintf(`{"model":"k3","max_tokens":32,"messages":[{"role":"user","content":"hi"}],"stream":%t}`, stream))
				path := "/v1/messages"
				if route == "messages" && !stream {
					payload, contentType = message, "application/json"
				}
				if route == "chat" {
					path = "/v1/chat/completions"
					body = []byte(`{"model":"k3","max_tokens":32,"messages":[{"role":"user","content":"hi"}],"stream":true}`)
				}
				if route == "responses" {
					path = "/v1/responses"
					body = []byte(`{"model":"k3","input":"hi","stream":true}`)
				}
				upstream := &httpUpstreamRecorder{resp: &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{contentType}, "X-Request-Id": []string{"native-cache"}},
					Body:       io.NopCloser(strings.NewReader(payload)),
				}}
				svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
				recorder := httptest.NewRecorder()
				ctx, _ := gin.CreateTestContext(recorder)
				ctx.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(body)))
				account := nativeAnthropicTestAccount()
				var result *OpenAIForwardResult
				var err error
				switch route {
				case "messages":
					result, err = svc.ForwardAsAnthropic(context.Background(), ctx, account, body, "", "")
				case "chat":
					result, err = svc.ForwardAsChatCompletions(context.Background(), ctx, account, body, "", "")
				case "responses":
					result, err = svc.Forward(context.Background(), ctx, account, body)
				}
				require.NoError(t, err)
				require.NotNil(t, result)
				require.Equal(t, http.StatusOK, recorder.Code)
				require.Len(t, upstream.requests, 1)
				require.Equal(t, uncachedInput+7+aggregate, result.Usage.InputTokens)
				require.Equal(t, aggregate, result.Usage.CacheCreationInputTokens)
				// 5m/1h 明细只从 Messages 路由的直通解析里带得出来；chat/responses 走
				// mergeAnthropicUsage（gateway_forward_as_responses.go:293），那里目前
				// 只映射聚合值，不映射 TTL 拆分——这是本 PR 之外的既有差异，单独记录。
				if route == "messages" {
					require.Equal(t, ttl5m, result.Usage.CacheCreation5mTokens)
					require.Equal(t, ttl1h, result.Usage.CacheCreation1hTokens)
				}
				require.Equal(t, 7, result.Usage.CacheReadInputTokens)
				assertNativeCacheRecordUsage(t, result, account, uncachedInput)
			})
		}
	}
}

// assertNativeCacheRecordUsage 走 RecordUsage，断言上面映射出来的缓存创建三桶
// 真的进了 usage_log：接线里任何一环丢掉，这里就红。
func assertNativeCacheRecordUsage(t *testing.T, result *OpenAIForwardResult, account *Account, uncachedInput int, expectedCacheCosts ...float64) {
	t.Helper()
	usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
	billingRepo := &openAIRecordUsageBillingRepoStub{}
	svc := newOpenAIRecordUsageServiceWithBillingRepoForTest(usageRepo, billingRepo, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
	svc.billingService = newTestBillingServiceWithPrices(map[string]*ModelPricing{
		"kimi-k3": {
			InputPricePerToken: 0.001, OutputPricePerToken: 0.002, CacheReadPricePerToken: 0.0001,
			CacheCreationPricePerToken: 0.002, SupportsCacheBreakdown: true,
			CacheCreation5mPrice: 0.002, CacheCreation1hPrice: 0.004,
		},
	})
	groupID := int64(10)
	require.NoError(t, svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
		Result: result, Account: account, User: &User{ID: 601},
		APIKey: &APIKey{ID: 501, GroupID: &groupID, Group: &Group{ID: groupID, Platform: account.Platform, RateMultiplier: 0.5}},
	}))
	require.Equal(t, 1, usageRepo.calls)
	require.Equal(t, uncachedInput, usageRepo.lastLog.InputTokens)
	require.Equal(t, result.Usage.CacheCreationInputTokens, usageRepo.lastLog.CacheCreationTokens)
	require.Equal(t, result.Usage.CacheCreation5mTokens, usageRepo.lastLog.CacheCreation5mTokens)
	require.Equal(t, result.Usage.CacheCreation1hTokens, usageRepo.lastLog.CacheCreation1hTokens)
	if len(expectedCacheCosts) > 0 {
		cacheCost := expectedCacheCosts[0]
		require.InDelta(t, cacheCost, usageRepo.lastLog.CacheCreationCost, 1e-12)
		totalCost := float64(uncachedInput)*0.001 + float64(result.Usage.OutputTokens)*0.002 +
			float64(result.Usage.CacheReadInputTokens)*0.0001 + cacheCost
		require.InDelta(t, totalCost, usageRepo.lastLog.TotalCost, 1e-12)
		require.InDelta(t, totalCost*0.5, usageRepo.lastLog.ActualCost, 1e-12)
		require.NotNil(t, billingRepo.lastCmd)
		require.InDelta(t, totalCost*0.5, billingRepo.lastCmd.BalanceCost, 1e-12)
	}
}
