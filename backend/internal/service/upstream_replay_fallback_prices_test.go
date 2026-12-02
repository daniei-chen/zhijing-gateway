//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/daniei-chen/zhijing-gateway/internal/config"
)

// Gemini 4 Hydrogen：$1.50 输入 / $7.50 输出 / $0.075 缓存读取（每百万 token），
// Priority 档 1.8 倍，单一价档不分提示词长度。
func TestFallbackPricing_Gemini4Hydrogen(t *testing.T) {
	svc := NewBillingService(&config.Config{}, nil)
	tokens := UsageTokens{InputTokens: 1_000_000, OutputTokens: 1_000_000, CacheReadTokens: 1_000_000}
	for _, tc := range []struct {
		model       string
		serviceTier string
		input       float64
		output      float64
		read        float64
	}{
		{"gemini-4-hydrogen", "", 1.5, 7.5, 0.075},
		{"models/gemini-4-hydrogen", "", 1.5, 7.5, 0.075},
		{"projects/p/locations/global/publishers/google/models/gemini-4-hydrogen", "", 1.5, 7.5, 0.075},
		{"gemini-4-hydrogen", "priority", 2.7, 13.5, 0.135},
	} {
		t.Run(tc.model+"/"+tc.serviceTier, func(t *testing.T) {
			cost, err := svc.CalculateCostWithServiceTier(tc.model, tokens, 1, tc.serviceTier)
			require.NoError(t, err)
			require.InDelta(t, tc.input, cost.InputCost, 1e-12)
			require.InDelta(t, tc.output, cost.OutputCost, 1e-12)
			require.InDelta(t, tc.read, cost.CacheReadCost, 1e-12)
			require.InDelta(t, tc.input+tc.output+tc.read, cost.TotalCost, 1e-12)
		})
	}

	pricing, err := svc.GetModelPricing("gemini-4-hydrogen")
	require.NoError(t, err)
	require.Zero(t, pricing.LongContextInputThreshold, "Hydrogen 不分提示词长度")
	require.Zero(t, svc.CacheStoragePricePerTokenHour("gemini-4-hydrogen"), "Hydrogen 只支持隐式缓存，无存储价")
}

// 硅基流动 Qwen3-Embedding：只按输入计费（输出价 0），仅白名单 8b / 4b / 0.6b。
func TestFallbackPricing_Qwen3Embedding(t *testing.T) {
	svc := NewBillingService(&config.Config{}, nil)
	for _, tc := range []struct {
		model string
		input float64
	}{
		{"Qwen/Qwen3-Embedding-8B", 0.04e-6},
		{"qwen3-embedding-8b", 0.04e-6},
		{"Qwen/Qwen3-Embedding-4B", 0.02e-6},
		{"Qwen/Qwen3-Embedding-0.6B", 0.01e-6},
		{"qwen3-embedding-0-6b", 0.01e-6},
	} {
		t.Run(tc.model, func(t *testing.T) {
			pricing, err := svc.GetModelPricing(tc.model)
			require.NoError(t, err, "model %s should resolve fallback pricing", tc.model)
			require.InDelta(t, tc.input, pricing.InputPricePerToken, 1e-15)
			require.Zero(t, pricing.OutputPricePerToken, "embedding has no output cost")
		})
	}
	for _, model := range []string{"Qwen/Qwen3-Embedding-2B", "qwen3-embedding-unknown"} {
		_, err := svc.GetModelPricing(model)
		require.ErrorIs(t, err, ErrModelPricingUnavailable, "未知档位不回退：%s", model)
	}
}

// 硅基流动 Qwen3-Reranker：只按输入计费，仅白名单 8b / 4b / 0.6b；
// qwen3-vl-reranker-8b 与 bge-reranker 不属于这一族。
func TestFallbackPricing_Qwen3Reranker(t *testing.T) {
	svc := NewBillingService(&config.Config{}, nil)
	for _, tc := range []struct {
		model string
		input float64
	}{
		{"Qwen/Qwen3-Reranker-8B", 0.04e-6},
		{"qwen3-reranker-8b", 0.04e-6},
		{"Qwen/Qwen3-Reranker-4B", 0.02e-6},
		{"Qwen/Qwen3-Reranker-0.6B", 0.01e-6},
		{"qwen3-reranker-0-6b", 0.01e-6},
	} {
		t.Run(tc.model, func(t *testing.T) {
			pricing, err := svc.GetModelPricing(tc.model)
			require.NoError(t, err, "model %s should resolve fallback pricing", tc.model)
			require.InDelta(t, tc.input, pricing.InputPricePerToken, 1e-15)
			require.Zero(t, pricing.OutputPricePerToken, "rerank has no output cost")
		})
	}
	for _, model := range []string{"Qwen/Qwen3-Reranker-2B", "qwen3-vl-reranker-8b"} {
		_, err := svc.GetModelPricing(model)
		require.ErrorIs(t, err, ErrModelPricingUnavailable, "不在白名单的 reranker 不回退：%s", model)
	}
}

// 生产症状：/v1/rerank 用量只回传输入 token，无兜底价时按 pricing_missing_record_zero_cost
// 记 0 成本。补价后该路径必须算出 $0.04/MTok 的真实成本。
func TestCalculateOpenAIRecordUsageCost_Qwen3RerankerFallbackFromReplayPricing(t *testing.T) {
	svc := &OpenAIGatewayService{billingService: newTestBillingService()}
	apiKey := &APIKey{Group: &Group{ID: 1, Platform: PlatformOpenAI}}
	result := &OpenAIForwardResult{Model: "Qwen/Qwen3-Reranker-8B"}

	cost, err := svc.calculateOpenAIRecordUsageCost(
		context.Background(), result, apiKey, []string{"Qwen/Qwen3-Reranker-8B"},
		1.0, 1.0, 1.0, 1.0, UsageTokens{InputTokens: 1000}, "", nil, false, time.Time{},
	)
	require.NoError(t, err)
	require.False(t, isUsagePricingUnavailableError(err), "补兜底价后不得再按无价可循处理")
	require.NotNil(t, cost)
	require.InDelta(t, 1000*0.04e-6, cost.TotalCost, 1e-12)
}
