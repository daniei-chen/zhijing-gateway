package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/daniei-chen/zhijing-gateway/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func newJSONBodyWithSSEContentTypeResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestHandleNonStreamingResponse_JSONBodyWithSSEContentTypeKeepsUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	body := `{"id":"resp_json_sse","object":"response","model":"gpt-5.4","status":"completed",` +
		`"output":[{"type":"message","content":[{"type":"output_text","text":"hello"}]}],` +
		`"usage":{"input_tokens":11,"output_tokens":22,"total_tokens":33}}`
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	resp := newJSONBodyWithSSEContentTypeResponse(body)

	result, err := svc.handleNonStreamingResponse(context.Background(), resp, c, &Account{ID: 1, Type: AccountTypeAPIKey}, "gpt-5.4", "gpt-5.4")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 11, result.InputTokens)
	require.Equal(t, 22, result.OutputTokens)
	require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	require.Equal(t, "resp_json_sse", gjson.Get(rec.Body.String(), "id").String())
	require.Equal(t, "hello", gjson.Get(rec.Body.String(), "output.0.content.0.text").String())
}

func TestHandleNonStreamingResponsePassthrough_JSONBodyWithSSEContentTypeKeepsUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	body := `{"id":"resp_json_sse_passthrough","object":"response","model":"gpt-5.4","status":"completed",` +
		`"output":[{"type":"message","content":[{"type":"output_text","text":"hello"}]}],` +
		`"usage":{"input_tokens":7,"output_tokens":9,"total_tokens":16}}`
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	resp := newJSONBodyWithSSEContentTypeResponse(body)

	result, err := svc.handleNonStreamingResponsePassthrough(context.Background(), resp, c, &Account{ID: 1, Type: AccountTypeAPIKey}, "gpt-5.4", "gpt-5.4")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 7, result.InputTokens)
	require.Equal(t, 9, result.OutputTokens)
	require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	require.Equal(t, "resp_json_sse_passthrough", gjson.Get(rec.Body.String(), "id").String())
	require.Equal(t, "hello", gjson.Get(rec.Body.String(), "output.0.content.0.text").String())
}

func TestHandleNonStreamingResponse_SSEContentTypeWithoutJSONUsageStillUsesSSEBridge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	body := `{"id":"resp_no_usage","object":"response","model":"gpt-5.4","status":"completed","output":[]}`
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	resp := newJSONBodyWithSSEContentTypeResponse(body)

	result, err := svc.handleNonStreamingResponse(context.Background(), resp, c, &Account{ID: 1, Type: AccountTypeAPIKey}, "gpt-5.4", "gpt-5.4")
	require.NoError(t, err)
	require.NotNil(t, result)
	// No JSON usage exists, so the request keeps the legacy SSE-bridge path.
	require.Zero(t, result.InputTokens)
	require.Zero(t, result.OutputTokens)
	require.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
	require.Contains(t, rec.Body.String(), "resp_no_usage")
}

func TestHandleNonStreamingResponsePassthrough_SSEContentTypeWithoutJSONUsageStillUsesSSEBridge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	body := `{"id":"resp_no_usage_passthrough","object":"response","model":"gpt-5.4","status":"completed","output":[]}`
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	resp := newJSONBodyWithSSEContentTypeResponse(body)

	result, err := svc.handleNonStreamingResponsePassthrough(context.Background(), resp, c, &Account{ID: 1, Type: AccountTypeAPIKey}, "gpt-5.4", "gpt-5.4")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Zero(t, result.InputTokens)
	require.Zero(t, result.OutputTokens)
	require.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
	require.Contains(t, rec.Body.String(), "resp_no_usage_passthrough")
}

func TestHandleNonStreamingResponse_SSEBodyWithSSEContentTypeUsesSSEBridge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	body := "event: response.completed\n" +
		`data: {"type":"response.completed","response":{"id":"resp_sse","usage":{"input_tokens":3,"output_tokens":4}}}` + "\n\n"
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	resp := newJSONBodyWithSSEContentTypeResponse(body)

	result, err := svc.handleNonStreamingResponse(context.Background(), resp, c, &Account{ID: 1, Type: AccountTypeAPIKey}, "gpt-5.4", "gpt-5.4")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 3, result.InputTokens)
	require.Equal(t, 4, result.OutputTokens)
	require.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	require.Equal(t, "resp_sse", gjson.Get(rec.Body.String(), "id").String())
}

func TestHandleNonStreamingResponsePassthrough_SSEBodyWithSSEContentTypeUsesSSEBridge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	body := "event: response.completed\n" +
		`data: {"type":"response.completed","response":{"id":"resp_sse_passthrough","usage":{"input_tokens":5,"output_tokens":6}}}` + "\n\n"
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	resp := newJSONBodyWithSSEContentTypeResponse(body)

	result, err := svc.handleNonStreamingResponsePassthrough(context.Background(), resp, c, &Account{ID: 1, Type: AccountTypeAPIKey}, "gpt-5.4", "gpt-5.4")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 5, result.InputTokens)
	require.Equal(t, 6, result.OutputTokens)
	require.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	require.Equal(t, "resp_sse_passthrough", gjson.Get(rec.Body.String(), "id").String())
}

func TestHandleNonStreamingResponse_MislabeledJSONPreservesDetailedUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	response := `{"id":"resp_details","output":[{"type":"message","content":[{"type":"output_text","text":"data: hello"}]}],` +
		`"usage":{"input_tokens":40,"output_tokens":9,"total_tokens":49,` +
		`"input_tokens_details":{"cached_tokens":5,"image_tokens":7},"output_tokens_details":{"image_tokens":3}}}`
	envelopes := []struct {
		name string
		body string
		path string
	}{
		{name: "direct", body: response},
		{name: "response", body: `{"response":` + response + `}`, path: "response."},
		{name: "data", body: `{"success":true,"data":` + response + `}`, path: "data."},
		{name: "data response", body: `{"success":true,"data":{"response":` + response + `}}`, path: "data.response."},
	}
	handlers := []struct {
		name        string
		passthrough bool
	}{
		{name: "normal"},
		{name: "passthrough", passthrough: true},
	}
	for _, handler := range handlers {
		for _, envelope := range envelopes {
			t.Run(handler.name+"/"+envelope.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
				cfg := &config.Config{}
				cfg.Security.ResponseHeaders.Enabled = true
				svc := &OpenAIGatewayService{cfg: cfg}
				resp := newJSONBodyWithSSEContentTypeResponse(envelope.body)
				account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
				var usage *OpenAIUsage
				if handler.passthrough {
					result, err := svc.handleNonStreamingResponsePassthrough(context.Background(), resp, c, account, "gpt-5.4", "gpt-5.4")
					require.NoError(t, err)
					require.NotNil(t, result)
					usage = result.OpenAIUsage
				} else {
					result, err := svc.handleNonStreamingResponse(context.Background(), resp, c, account, "gpt-5.4", "gpt-5.4")
					require.NoError(t, err)
					require.NotNil(t, result)
					usage = result.OpenAIUsage
				}
				require.NotNil(t, usage)
				require.Equal(t, 40, usage.InputTokens)
				require.Equal(t, 9, usage.OutputTokens)
				require.Equal(t, 5, usage.CacheReadInputTokens)
				require.Equal(t, 7, usage.ImageInputTokens)
				require.Equal(t, 3, usage.ImageOutputTokens)
				require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
				require.Equal(t, "resp_details", gjson.Get(rec.Body.String(), envelope.path+"id").String())
				require.Equal(t, "data: hello", gjson.Get(rec.Body.String(), envelope.path+"output.0.content.0.text").String())
			})
		}
	}
}
