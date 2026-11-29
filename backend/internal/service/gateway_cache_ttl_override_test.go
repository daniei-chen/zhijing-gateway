//go:build unit

package service

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// 来源 Wei-Shaw/sub2api bcb051213。这两个函数是「TTL 覆写」的计费口径本身：
// applyCacheTTLOverride 决定 usage 的聚合值与 5m/1h 明细谁为准，
// rewriteCacheCreationJSON 决定客户端在响应里看到的 cache_creation 是否同一口径。
func TestApplyCacheTTLOverrideAuthoritativeTotal(t *testing.T) {
	for _, test := range []struct {
		name    string
		usage   ClaudeUsage
		total   int
		changed bool
	}{
		{"partial details", ClaudeUsage{CacheCreationInputTokens: 11000, CacheCreation1hTokens: 3000, cacheCreationInputTokensPresent: true}, 11000, true},
		{"oversized details", ClaudeUsage{CacheCreationInputTokens: 100, CacheCreation5mTokens: 50, CacheCreation1hTokens: 200, cacheCreationInputTokensPresent: true}, 100, true},
		{"explicit zero", ClaudeUsage{CacheCreation5mTokens: 50, CacheCreation1hTokens: 200, cacheCreationInputTokensPresent: true}, 0, true},
		{"synthetic positive aggregate", ClaudeUsage{CacheCreationInputTokens: 11000, CacheCreation1hTokens: 3000}, 11000, true},
		{"synthetic detail only", ClaudeUsage{CacheCreation5mTokens: 50, CacheCreation1hTokens: 200}, 250, true},
		{"synthetic negative detail", ClaudeUsage{CacheCreation5mTokens: -50, CacheCreation1hTokens: 200}, 200, true},
		{"aggregate only", ClaudeUsage{CacheCreationInputTokens: 11000}, 11000, true},
		{"empty", ClaudeUsage{}, 0, false},
	} {
		for _, target := range []string{"5m", "1h"} {
			t.Run(test.name+"/"+target, func(t *testing.T) {
				usage := test.usage
				require.Equal(t, test.changed, applyCacheTTLOverride(&usage, target))
				want5m, want1h := 0, test.total
				if target == "5m" {
					want5m, want1h = test.total, 0
				}
				require.Equal(t, want5m, usage.CacheCreation5mTokens)
				require.Equal(t, want1h, usage.CacheCreation1hTokens)
				require.Equal(t, test.usage.CacheCreationInputTokens, usage.CacheCreationInputTokens)
				require.Equal(t, test.usage.cacheCreationInputTokensPresent, usage.cacheCreationInputTokensPresent)
				snapshot := usage
				require.False(t, applyCacheTTLOverride(&usage, target))
				require.Equal(t, snapshot, usage)
			})
		}
	}
}

type cacheTTLOverrideBoundaryCase struct {
	name      string
	snapshots []string
	aggregate int
	present   bool
	ttl5m     int
	ttl1h     int
	rawCost   float64
}

func cacheTTLOverrideBoundaryCases() []cacheTTLOverrideBoundaryCase {
	return []cacheTTLOverrideBoundaryCase{
		{"growing aggregate", []string{`{"cache_creation_input_tokens":3000,"cache_creation":{"ephemeral_1h_input_tokens":3000}}`, `{"cache_creation_input_tokens":11000}`}, 11000, true, 0, 3000, 28},
		{"explicit zero delta", []string{`{"cache_creation_input_tokens":3000,"cache_creation":{"ephemeral_1h_input_tokens":3000}}`, `{"cache_creation_input_tokens":0}`}, 0, true, 0, 3000, 0},
		{"oversized details", []string{`{"cache_creation_input_tokens":100,"cache_creation":{"ephemeral_5m_input_tokens":50,"ephemeral_1h_input_tokens":200}}`}, 100, true, 50, 200, 0.36},
		{"explicit zero snapshot", []string{`{"cache_creation_input_tokens":0,"cache_creation":{"ephemeral_5m_input_tokens":50,"ephemeral_1h_input_tokens":200}}`}, 0, true, 50, 200, 0},
		{"detail only", []string{`{"cache_creation":{"ephemeral_5m_input_tokens":50,"ephemeral_1h_input_tokens":200}}`}, 250, false, 50, 200, 0.9},
		{"null aggregate", []string{`{"cache_creation_input_tokens":null,"cache_creation":{"ephemeral_5m_input_tokens":50,"ephemeral_1h_input_tokens":200}}`}, 250, false, 50, 200, 0.9},
		{"aggregate only", []string{`{"cache_creation_input_tokens":11000}`}, 11000, true, 0, 0, 22},
	}
}

func cacheTTLOverrideBoundaryResponse(test cacheTTLOverrideBoundaryCase, stream bool, cacheRead int) string {
	base := `"input_tokens":10,"output_tokens":2,"cache_read_input_tokens":` + strconv.Itoa(cacheRead)
	if !stream {
		cache := `"cache_creation":{"ephemeral_5m_input_tokens":` + strconv.Itoa(test.ttl5m) + `,"ephemeral_1h_input_tokens":` + strconv.Itoa(test.ttl1h) + `}`
		if test.present {
			cache += `,"cache_creation_input_tokens":` + strconv.Itoa(test.aggregate)
		}
		return `{"id":"msg_cache","type":"message","role":"assistant","model":"k3","content":[],"usage":{` + base + `,` + cache + `}}`
	}
	payload := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_cache\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"k3\",\"content\":[],\"usage\":{" + base + "," + strings.TrimPrefix(test.snapshots[0], "{") + "}}\n\n"
	for _, snapshot := range test.snapshots {
		for range 2 {
			payload += "event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":" + snapshot + "}\n\n"
		}
	}
	payload += "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	return payload
}

func TestRewriteCacheCreationJSONAuthoritativeTotal(t *testing.T) {
	for _, test := range cacheTTLOverrideBoundaryCases() {
		for _, target := range []string{"5m", "1h"} {
			t.Run(test.name+"/"+target, func(t *testing.T) {
				var response struct {
					Usage map[string]any `json:"usage"`
				}
				require.NoError(t, json.Unmarshal([]byte(cacheTTLOverrideBoundaryResponse(test, false, 0)), &response))
				aggregate, present := response.Usage["cache_creation_input_tokens"]
				require.True(t, rewriteCacheCreationJSON(response.Usage, target))
				want5m, want1h := 0, test.aggregate
				if target == "5m" {
					want5m, want1h = test.aggregate, 0
				}
				details := response.Usage["cache_creation"].(map[string]any)
				require.EqualValues(t, want5m, details["ephemeral_5m_input_tokens"])
				require.EqualValues(t, want1h, details["ephemeral_1h_input_tokens"])
				require.False(t, rewriteCacheCreationJSON(response.Usage, target))
				afterAggregate, afterPresent := response.Usage["cache_creation_input_tokens"]
				require.Equal(t, aggregate, afterAggregate)
				require.Equal(t, present, afterPresent)
			})
		}
	}
}
