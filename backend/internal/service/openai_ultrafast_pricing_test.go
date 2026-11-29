//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/daniei-chen/zhijing-gateway/internal/config"
	"github.com/stretchr/testify/require"
)

// 同一组 token 在标准价 $2/MTok 输入、$10/MTok 输出下是 $12；Ultra Fast 6x = $72。
const ultrafastStubCatalogJSON = `{
	"gpt-6.1-sol": {"litellm_provider":"openai","input_cost_per_token":0.000002,"output_cost_per_token":0.00001},
	"gpt-6.2-sol": {"litellm_provider":"openai","input_cost_per_token":0.000002,"output_cost_per_token":0.00001},
	"gpt-6.2-astra": {"litellm_provider":"openai","input_cost_per_token":0.000002,"output_cost_per_token":0.00001},
	"gpt-6-sol": {"litellm_provider":"openai","input_cost_per_token":0.000002,"output_cost_per_token":0.00001}
}`

func newUltrafastTestBilling(t *testing.T) *BillingService {
	t.Helper()
	return NewBillingService(&config.Config{}, newStubPricingServiceFromJSON(t, ultrafastStubCatalogJSON))
}

func ultrafastTestTokens() UsageTokens {
	return UsageTokens{InputTokens: 1_000_000, OutputTokens: 1_000_000}
}

// ultrafastTokenCost 走用户计费入口（billing_service.go），时点由调用方注入。
func ultrafastTokenCost(t *testing.T, svc *BillingService, model, serviceTier string, tokens UsageTokens, at time.Time) *CostBreakdown {
	t.Helper()
	resolver := NewModelPricingResolver(nil, svc)
	resolved := resolver.Resolve(context.Background(), PricingInput{Model: model})
	cost, err := svc.CalculateCostUnified(CostInput{
		Ctx:             context.Background(),
		Model:           model,
		Tokens:          tokens,
		RateMultiplier:  1,
		ServiceTier:     serviceTier,
		PricingAt:       at,
		Resolver:        resolver,
		Resolved:        resolved,
	})
	require.NoError(t, err)
	require.NotNil(t, cost)
	return cost
}

// TestUltrafastMultiplierGPT61SolChargesSixTimesStandard 覆盖 gpt-6.1-sol：上游目录
// 6x，旧实现跟 priority 一起走 2x 兜底（少收 3 倍）。
func TestUltrafastMultiplierGPT61SolChargesSixTimesStandard(t *testing.T) {
	svc := newUltrafastTestBilling(t)
	tokens := ultrafastTestTokens()
	at := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

	standard := ultrafastTokenCost(t, svc, "gpt-6.1-sol", "", tokens, at)
	require.InDelta(t, 12.0, standard.TotalCost, 1e-9)

	ultrafast := ultrafastTokenCost(t, svc, "gpt-6.1-sol", OpenAIFastTierUltrafast, tokens, at)
	require.InDelta(t, 72.0, ultrafast.TotalCost, 1e-9, "gpt-6.1-sol Ultra Fast 必须按目录 6x 收")
	require.InDelta(t, 6.0, ultrafast.TotalCost/standard.TotalCost, 1e-12)
}

// TestUltrafastMultiplierGPT62FamilyPromoWindow 覆盖 GPT-6.2 家族的 3x 促销窗：
// 2027-03-01T08:00:00Z 之前 3x，到点回到 6x。时钟注入，不读系统时间。
func TestUltrafastMultiplierGPT62FamilyPromoWindow(t *testing.T) {
	svc := newUltrafastTestBilling(t)
	tokens := ultrafastTestTokens()

	for _, model := range []string{"gpt-6.2-sol", "gpt-6.2-astra"} {
		for _, tc := range []struct {
			name string
			at   time.Time
			want float64
		}{
			{name: "promo window", at: time.Date(2027, 2, 28, 0, 0, 0, 0, time.UTC), want: 3},
			{name: "one second before cutoff", at: time.Date(2027, 3, 1, 7, 59, 59, 0, time.UTC), want: 3},
			{name: "cutoff instant", at: time.Date(2027, 3, 1, 8, 0, 0, 0, time.UTC), want: 6},
			{name: "after cutoff", at: time.Date(2027, 3, 1, 8, 0, 1, 0, time.UTC), want: 6},
		} {
			t.Run(model+"/"+tc.name, func(t *testing.T) {
				standard := ultrafastTokenCost(t, svc, model, "", tokens, tc.at)
				require.InDelta(t, 12.0, standard.TotalCost, 1e-9)

				ultrafast := ultrafastTokenCost(t, svc, model, OpenAIFastTierUltrafast, tokens, tc.at)
				require.InDelta(t, 12.0*tc.want, ultrafast.TotalCost, 1e-9)
				require.InDelta(t, tc.want, ultrafast.TotalCost/standard.TotalCost, 1e-12)
			})
		}
	}
}

// TestUltrafastMultiplierBillingSitesAgree 要求两个收费点在同一个模型、同一档位、
// 同一时点上给出同一个倍率，并且那个倍率是正确值 6.0——只断言相等会漏掉
// 「两处一起错」。
func TestUltrafastMultiplierBillingSitesAgree(t *testing.T) {
	svc := newUltrafastTestBilling(t)
	tokens := ultrafastTestTokens()
	at := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	const model = "gpt-6.1-sol"

	standard := ultrafastTokenCost(t, svc, model, "", tokens, at)
	require.InDelta(t, 12.0, standard.TotalCost, 1e-9)

	userBilling := ultrafastTokenCost(t, svc, model, OpenAIFastTierUltrafast, tokens, at)

	// 第二收费点：账号统计定价优先级 3（account_stats_pricing.go tryModelFilePricing）。
	accountStats := tryModelFilePricing(svc, model, tokens, OpenAIFastTierUltrafast, at, true)
	require.NotNil(t, accountStats)

	require.InDelta(t, userBilling.TotalCost, *accountStats, 1e-9, "两个收费点必须一致")
	require.InDelta(t, 72.0, *accountStats, 1e-9, "账号统计收费点必须等于 6x 标准价")
	require.InDelta(t, 6.0, *accountStats/standard.TotalCost, 1e-12)
}

// TestOpenAIUltrafastBillingMultiplierMatrix 钉住目录白名单：只有上游声明支持
// Ultra Fast 的模型有目录倍率，其余模型返回 0 沿用通用兜底（行为不变）。
func TestOpenAIUltrafastBillingMultiplierMatrix(t *testing.T) {
	promo := time.Date(2027, 2, 28, 0, 0, 0, 0, time.UTC)
	post := time.Date(2027, 3, 1, 8, 0, 1, 0, time.UTC)
	for _, tc := range []struct {
		model string
		at    time.Time
		want  float64
	}{
		{model: "gpt-6", at: post, want: 6},
		{model: "gpt-6-astra", at: post, want: 6},
		{model: "openai/gpt-6-astra", at: post, want: 6},
		{model: "gpt-6.1-sol", at: post, want: 6},
		{model: "gpt-6.1-sol-high", at: post, want: 6},
		{model: "gpt-6.2-sol", at: promo, want: 3},
		{model: "gpt-6.2-astra", at: promo, want: 3},
		{model: "gpt-6.2-sol", at: post, want: 6},
		{model: "gpt-6-sol", at: post, want: 0},
		{model: "gpt-6.1-terra", at: post, want: 0},
		{model: "claude-sonnet-4", at: post, want: 0},
	} {
		require.InDelta(t, tc.want, openAIUltrafastBillingMultiplierAt(tc.model, tc.at), 1e-12, "%s @ %s", tc.model, tc.at)
	}
}
