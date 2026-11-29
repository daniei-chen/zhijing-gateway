package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/daniei-chen/zhijing-gateway/internal/config"
)

// override_file 里显式给出的 DeepSeek token 单价是运营者终价（含 0），
// 不被官方价强制覆盖，也不叠加高峰倍率；未显式给出的字段仍走官方价与峰谷规则。
func TestDeepSeekOverrideFileTokenPrices(t *testing.T) {
	type prices struct{ input, output, cacheRead float64 }
	official := prices{deepseekFlashOffPeakInputPrice, deepseekFlashOffPeakOutputPrice, deepseekFlashOffPeakCacheRead}
	officialPeak := prices{official.input * 2, official.output * 2, official.cacheRead * 2}
	custom := prices{2e-6, 3e-6, 4e-7}
	fullPatch := `{"input_cost_per_token":0.000002,"output_cost_per_token":0.000003,"cache_read_input_token_cost":0.0000004}`
	cases := []struct {
		name, model, layer, patch string
		offPeak, peak             prices
	}{
		{"flash full", "deepseek-flash", "catalog", fullPatch, custom, custom},
		{"pro full", "deepseek-v4-pro", "catalog", fullPatch, custom, custom},
		{"fallback full", "deepseek-flash", "fallback", fullPatch, custom, custom},
		{"override only", "deepseek-flash", "override", fullPatch, custom, custom},
		{"input only", "deepseek-flash", "catalog", `{"input_cost_per_token":0.000002}`,
			prices{2e-6, official.output, official.cacheRead},
			prices{2e-6, officialPeak.output, officialPeak.cacheRead}},
		{"zero input", "deepseek-flash", "catalog", `{"input_cost_per_token":0}`,
			prices{0, official.output, official.cacheRead},
			prices{0, officialPeak.output, officialPeak.cacheRead}},
		{"zero output", "deepseek-flash", "catalog", `{"output_cost_per_token":0}`,
			prices{official.input, 0, official.cacheRead},
			prices{officialPeak.input, 0, officialPeak.cacheRead}},
		{"zero cache read", "deepseek-flash", "catalog", `{"cache_read_input_token_cost":0}`,
			prices{official.input, official.output, 0},
			prices{officialPeak.input, officialPeak.output, 0}},
		{"metadata only", "deepseek-flash", "catalog", `{"supports_prompt_caching":true}`, official, officialPeak},
		{"null input", "deepseek-flash", "catalog", `{"input_cost_per_token":null}`, official, officialPeak},
		{"negative input", "deepseek-flash", "catalog", `{"input_cost_per_token":-0.000002}`, official, officialPeak},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := &config.Config{}
			cfg.Pricing.DataDir = dir
			cfg.Pricing.OverrideFile = filepath.Join(dir, "overrides.json")
			require.NoError(t, os.WriteFile(cfg.Pricing.OverrideFile, []byte(`{"`+tc.model+`":`+tc.patch+`}`), 0644))
			// 故意写一份过时的目录价：运营者没显式覆盖的字段必须仍被官方价修正。
			catalog := []byte(`{"` + tc.model + `":{"input_cost_per_token":0.00001,"output_cost_per_token":0.00002,"cache_read_input_token_cost":0.000001}}`)
			if tc.layer == "fallback" {
				cfg.Pricing.FallbackFile = filepath.Join(dir, "fallback.json")
				require.NoError(t, os.WriteFile(cfg.Pricing.FallbackFile, catalog, 0644))
			}
			if tc.layer != "catalog" {
				catalog = []byte(`{"other-model":{"input_cost_per_token":0.000001}}`)
			}
			svc := &PricingService{cfg: cfg}
			require.NoError(t, os.WriteFile(svc.getPricingFilePath(), catalog, 0644))
			require.NoError(t, svc.loadPricingData(svc.getPricingFilePath()))

			billing := NewBillingService(cfg, svc)
			resolver := NewModelPricingResolver(nil, billing)
			tokens := UsageTokens{InputTokens: 1000, OutputTokens: 500, CacheReadTokens: 2000}
			for _, slot := range []struct {
				name string
				at   time.Time
				want prices
			}{
				{"off peak", time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC), tc.offPeak},
				{"peak", time.Date(2026, 8, 24, 2, 0, 0, 0, time.UTC), tc.peak},
			} {
				t.Run(slot.name, func(t *testing.T) {
					cost, err := billing.CalculateCostUnified(CostInput{
						Ctx: context.Background(), Model: tc.model, Tokens: tokens, RateMultiplier: 1.25,
						Resolver: resolver, PricingAt: slot.at,
					})
					require.NoError(t, err)
					require.InDelta(t, 1000*slot.want.input, cost.InputCost, 1e-12)
					require.InDelta(t, 500*slot.want.output, cost.OutputCost, 1e-12)
					require.InDelta(t, 2000*slot.want.cacheRead, cost.CacheReadCost, 1e-12)
					want := 1000*slot.want.input + 500*slot.want.output + 2000*slot.want.cacheRead
					require.InDelta(t, want, cost.TotalCost, 1e-12)
					require.InDelta(t, want*1.25, cost.ActualCost, 1e-12)
					// 第二个收费点（账号统计）必须给出同一个数。
					stats := tryModelFilePricing(billing, tc.model, tokens, "", slot.at, false)
					require.NotNil(t, stats)
					require.InDelta(t, want, *stats, 1e-12, "account statistics use the same override rates")
				})
			}
			// 目录查询与旧接口估算同样保留覆盖价。
			pricing, err := billing.GetModelPricing(tc.model)
			require.NoError(t, err)
			require.InDelta(t, tc.offPeak.input, pricing.InputPricePerToken, 1e-15)
			require.InDelta(t, tc.offPeak.output, pricing.OutputPricePerToken, 1e-15)
			require.InDelta(t, tc.offPeak.cacheRead, pricing.CacheReadPricePerToken, 1e-15)
			estimate, err := billing.CalculateCost(tc.model, tokens, 1)
			require.NoError(t, err)
			want := 1000*tc.offPeak.input + 500*tc.offPeak.output + 2000*tc.offPeak.cacheRead
			require.InDelta(t, want, estimate.TotalCost, 1e-12)
		})
	}
}

// 覆盖文件被改写或删除后热重载必须丢掉上一次的覆盖结论（回到官方价 + 峰谷）。
func TestDeepSeekOverrideFileReloadRestoresOfficialPolicy(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{}
	cfg.Pricing.DataDir = dir
	cfg.Pricing.OverrideFile = filepath.Join(dir, "overrides.json")
	svc := &PricingService{cfg: cfg}
	require.NoError(t, os.WriteFile(svc.getPricingFilePath(),
		[]byte(`{"deepseek-flash":{"input_cost_per_token":0.00001,"output_cost_per_token":0.00002}}`), 0644))
	require.NoError(t, os.WriteFile(cfg.Pricing.OverrideFile,
		[]byte(`{"deepseek-flash":{"input_cost_per_token":0.000002,"output_cost_per_token":0.000003,"cache_read_input_token_cost":0}}`), 0644))
	require.NoError(t, svc.loadPricingData(svc.getPricingFilePath()))

	billing := NewBillingService(cfg, svc)
	resolver := NewModelPricingResolver(nil, billing)
	check := func(wantInput, wantOutput, wantCacheRead float64) {
		t.Helper()
		cost, err := billing.CalculateCostUnified(CostInput{Ctx: context.Background(), Model: "deepseek-flash",
			Tokens: UsageTokens{InputTokens: 1000, OutputTokens: 500, CacheReadTokens: 2000}, RateMultiplier: 1,
			Resolver: resolver, PricingAt: time.Date(2026, 8, 24, 2, 0, 0, 0, time.UTC)})
		require.NoError(t, err)
		require.InDelta(t, wantInput, cost.InputCost, 1e-12)
		require.InDelta(t, wantOutput, cost.OutputCost, 1e-12)
		require.InDelta(t, wantCacheRead, cost.CacheReadCost, 1e-12)
	}
	check(0.002, 0.0015, 0)
	require.NoError(t, os.WriteFile(cfg.Pricing.OverrideFile, []byte(`{"deepseek-flash":{"output_cost_per_token":0}}`), 0644))
	svc.reloadIfCustomFilesChanged()
	check(0.0003, 0, 0.000012)
	require.NoError(t, os.Remove(cfg.Pricing.OverrideFile))
	svc.reloadIfCustomFilesChanged()
	check(0.0003, 0.0006, 0.000012)
}
