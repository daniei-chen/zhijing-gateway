//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/daniei-chen/zhijing-gateway/internal/config"
	"github.com/stretchr/testify/require"
)

// 标准价 $2/MTok 输入、$10/MTok 输出，1M input + 1M output = $12；Ultra Fast 6x = $72。
const ultrafastStubCatalogJSON = `{
	"gpt-6.1-sol": {"litellm_provider":"openai","input_cost_per_token":0.000002,"output_cost_per_token":0.00001},
	"gpt-6.2-sol": {"litellm_provider":"openai","input_cost_per_token":0.000002,"output_cost_per_token":0.00001},
	"gpt-6.2-astra": {"litellm_provider":"openai","input_cost_per_token":0.000002,"output_cost_per_token":0.00001}
}`

// ultrafastTestInstant 落在上游 gpt-6.2 族 3x 促销窗内（2027-03-01T08:00:00Z 之前），
// 用来证明我们**不**采纳那条促销——时钟固定，不读系统时间。
var ultrafastTestInstant = time.Date(2027, 2, 28, 0, 0, 0, 0, time.UTC)

func newUltrafastTestBilling(t *testing.T) *BillingService {
	t.Helper()
	return NewBillingService(&config.Config{}, newStubPricingServiceFromJSON(t, ultrafastStubCatalogJSON))
}

func ultrafastTestTokens() UsageTokens {
	return UsageTokens{InputTokens: 1_000_000, OutputTokens: 1_000_000}
}

// ultrafastTokenCost 走用户计费入口（billing_service.go），计费时点由调用方注入。
func ultrafastTokenCost(t *testing.T, svc *BillingService, model, serviceTier string, tokens UsageTokens, at time.Time) *CostBreakdown {
	t.Helper()
	resolver := NewModelPricingResolver(nil, svc)
	resolved := resolver.Resolve(context.Background(), PricingInput{Model: model})
	cost, err := svc.CalculateCostUnified(CostInput{
		Ctx:            context.Background(),
		Model:          model,
		Tokens:         tokens,
		RateMultiplier: 1,
		ServiceTier:    serviceTier,
		PricingAt:      at,
		Resolver:       resolver,
		Resolved:       resolved,
	})
	require.NoError(t, err)
	require.NotNil(t, cost)
	return cost
}

// assertUltrafastCost 断言实际金额，失败信息里同时印出两种口径的钱：
// 旧实现 2.0x 与我们的定价 6.0x（金额单位 USD，用同一份价格输入算出）。
func assertUltrafastCost(t *testing.T, label string, standard, got *CostBreakdown, wantMultiplier float64) {
	t.Helper()
	want := standard.TotalCost * wantMultiplier
	legacy := standard.TotalCost * 2
	require.InDeltaf(t, want, got.TotalCost, 1e-9,
		"%s（USD）：标准价 $%.6f；旧实现 2.0x = $%.6f；我们的定价 %.1fx = $%.6f；实际 $%.6f（差 $%.6f）",
		label, standard.TotalCost, legacy, wantMultiplier, want, got.TotalCost, got.TotalCost-want)
}

// TestUltrafastMultiplierGPT61SolChargesSixTimesStandard：任何模型、任何时点的
// Ultra Fast 都是 6x 标准价。旧实现让 ultrafast 跟着 priority 走 2x 兜底（少收 3 倍）。
func TestUltrafastMultiplierGPT61SolChargesSixTimesStandard(t *testing.T) {
	svc := newUltrafastTestBilling(t)
	tokens := ultrafastTestTokens()

	standard := ultrafastTokenCost(t, svc, "gpt-6.1-sol", "", tokens, ultrafastTestInstant)
	require.InDeltaf(t, 12.0, standard.TotalCost, 1e-9, "标准价基线（USD）应为 $12：1M input@$2/MTok + 1M output@$10/MTok")

	ultrafast := ultrafastTokenCost(t, svc, "gpt-6.1-sol", OpenAIFastTierUltrafast, tokens, ultrafastTestInstant)
	assertUltrafastCost(t, "gpt-6.1-sol Ultra Fast", standard, ultrafast, 6.0)
}

// TestUltrafastMultiplierForGPT62FollowsUpstreamPromo verifies the v0.2.27
// request-time price window for the gpt-6.2 family.
func TestUltrafastMultiplierForGPT62FollowsUpstreamPromo(t *testing.T) {
	svc := newUltrafastTestBilling(t)
	tokens := ultrafastTestTokens()

	for _, model := range []string{"gpt-6.2-sol", "gpt-6.2-astra"} {
		standard := ultrafastTokenCost(t, svc, model, "", tokens, ultrafastTestInstant)
		require.InDeltaf(t, 12.0, standard.TotalCost, 1e-9, "%s 标准价基线（USD）应为 $12", model)

		ultrafast := ultrafastTokenCost(t, svc, model, OpenAIFastTierUltrafast, tokens, ultrafastTestInstant)
		assertUltrafastCost(t, model+" Ultra Fast（上游促销窗内）", standard, ultrafast, 3.0)

		afterPromo := ultrafastTokenCost(t, svc, model, OpenAIFastTierUltrafast, tokens, time.Date(2027, 3, 1, 8, 0, 0, 0, time.UTC))
		assertUltrafastCost(t, model+" Ultra Fast（促销结束后）", standard, afterPromo, 6.0)
	}
}

// TestUltrafastMultiplierGPT6AstraStaysSixTimes：astra 的数字不变（目录里对 astra
// 显式写 6 的锚点与通用兜底现在同值，两条路径任一在就是 6x）。
func TestUltrafastMultiplierGPT6AstraStaysSixTimes(t *testing.T) {
	svc := newUltrafastTestBilling(t)
	tokens := UsageTokens{InputTokens: 1_000, OutputTokens: 500}

	standard := ultrafastTokenCost(t, svc, "gpt-6-astra", "", tokens, ultrafastTestInstant)
	require.InDeltaf(t, 0.035, standard.TotalCost, 1e-12, "gpt-6-astra 标准价基线（USD）应为 $0.035：1k input@$10/MTok + 500 output@$50/MTok")

	ultrafast := ultrafastTokenCost(t, svc, "gpt-6-astra", OpenAIFastTierUltrafast, tokens, ultrafastTestInstant)
	assertUltrafastCost(t, "gpt-6-astra Ultra Fast", standard, ultrafast, 6.0)
}

// TestPriorityAndFastMultipliersUnaffected：只动 ultrafast，priority / fast 仍是 2x，
// flex 仍是 0.5x，标准档仍是 1x。
func TestPriorityAndFastMultipliersUnaffected(t *testing.T) {
	require.InDelta(t, 2.0, serviceTierCostMultiplier("priority"), 1e-12)
	require.InDelta(t, 2.0, serviceTierCostMultiplier("fast"), 1e-12)
	require.InDelta(t, 2.0, serviceTierCostMultiplier(" Priority "), 1e-12)
	require.InDelta(t, 2.0, serviceTierCostMultiplier("ultrafast"), 1e-12)
	require.InDelta(t, 0.5, serviceTierCostMultiplier("flex"), 1e-12)
	require.InDelta(t, 1.0, serviceTierCostMultiplier(""), 1e-12)

	svc := newUltrafastTestBilling(t)
	tokens := ultrafastTestTokens()
	standard := ultrafastTokenCost(t, svc, "gpt-6.1-sol", "", tokens, ultrafastTestInstant)
	for _, tier := range []string{"priority", "fast"} {
		cost := ultrafastTokenCost(t, svc, "gpt-6.1-sol", tier, tokens, ultrafastTestInstant)
		require.InDeltaf(t, 24.0, cost.TotalCost, 1e-9,
			"%s（USD）：标准价 $%.6f；%s 2.0x = $%.6f；实际 $%.6f",
			tier, standard.TotalCost, tier, standard.TotalCost*2, cost.TotalCost)
	}
}

// TestUltrafastMultiplierHonorsExplicitPricingOverride：Ultra Fast 的默认值 6 走通用兜底，
// 但定价行显式给出 UltrafastMultiplier 时以显式值为准（`billing_service.go` 对
// gpt-6-astra 就是这样写的 6）。这条守住「将来改价改配置、不改代码」的通道。
func TestUltrafastMultiplierHonorsExplicitPricingOverride(t *testing.T) {
	pricing := &ModelPricing{
		InputPricePerToken:  2e-6,
		OutputPricePerToken: 10e-6,
		UltrafastMultiplier: 3,
	}
	require.InDelta(t, 3.0, configuredServiceTierMultiplier("ultrafast", pricing), 1e-12)

	cost := (&BillingService{}).computeTokenBreakdown(pricing, ultrafastTestTokens(), 1, "ultrafast", false)
	require.InDeltaf(t, 36.0, cost.TotalCost, 1e-12,
		"显式覆盖 3.0x（USD）：标准价 $12.000000；3.0x = $36.000000；6.0x 会是 $72.000000；实际 $%.6f", cost.TotalCost)
}

// TestUltrafastMultiplierBillingSitesAgree：两个收费点（billing_service.go 与
// account_stats_pricing.go 的优先级 3）在同一模型同一档位下必须给出同一个倍率，
// 而且那个倍率得是正确值 6.0——只断言相等会漏掉「两处一起少收」。
func TestUltrafastMultiplierBillingSitesAgree(t *testing.T) {
	svc := newUltrafastTestBilling(t)
	tokens := ultrafastTestTokens()
	const model = "gpt-6.1-sol"

	standard := ultrafastTokenCost(t, svc, model, "", tokens, ultrafastTestInstant)
	require.InDeltaf(t, 12.0, standard.TotalCost, 1e-9, "%s 标准价基线（USD）应为 $12", model)

	userBilling := ultrafastTokenCost(t, svc, model, OpenAIFastTierUltrafast, tokens, ultrafastTestInstant)

	// 第二收费点：账号统计定价优先级 3。
	accountStats := tryModelFilePricing(svc, model, tokens, OpenAIFastTierUltrafast, ultrafastTestInstant, true)
	require.NotNil(t, accountStats)

	require.InDeltaf(t, userBilling.TotalCost, *accountStats, 1e-9,
		"两个收费点必须一致（USD）：用户计费 $%.6f；账号统计 $%.6f", userBilling.TotalCost, *accountStats)
	require.InDeltaf(t, 72.0, *accountStats, 1e-9,
		"账号统计收费点（USD）：标准价 $%.6f；旧实现 2.0x = $%.6f；我们的定价 6.0x = $72.000000；实际 $%.6f",
		standard.TotalCost, standard.TotalCost*2, *accountStats)
}
