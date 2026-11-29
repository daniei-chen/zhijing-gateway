//go:build unit

package service

import (
	"testing"

	"github.com/daniei-chen/zhijing-gateway/internal/config"

	"github.com/stretchr/testify/require"
)

// 上游回灌第一批的钱账用例（源 6b4b37db..f53641e53）：
//
//	bcb051213 —— 未分类缓存创建 token 必须并进 5m 桶计价，不能归 $0
//	e6bde6b3c —— 原生 Anthropic 路由必须把 5m/1h 拆分带到计费侧
//
// 本文件只调用旧实现里已存在的符号，所以它在改动前就是红的（失败行见 PR 描述）。

func newCacheCreationTestBilling() *BillingService {
	return NewBillingService(&config.Config{}, nil)
}

const (
	test5mPrice = 2e-6
	test1hPrice = 6e-6
)

func breakdownPricing() *ModelPricing {
	return &ModelPricing{
		SupportsCacheBreakdown: true,
		CacheCreation5mPrice:   test5mPrice,
		CacheCreation1hPrice:   test1hPrice,
	}
}

// 未分类余额：上游只报了部分 5m/1h 明细时，剩余部分必须按 5m 单价计价。
// 旧实现只在「5m 与 1h 同时为 0」时回退，一旦只有一边有值，剩下的 token 直接归 $0。
func TestComputeCacheCreationCost_AllocatesUnclassifiedRemainder(t *testing.T) {
	bs := newCacheCreationTestBilling()
	pricing := breakdownPricing()

	cases := []struct {
		name   string
		tokens UsageTokens
		want   float64
	}{
		{
			name:   "no detail at all falls back to 5m price",
			tokens: UsageTokens{CacheCreationTokens: 100},
			want:   100 * test5mPrice,
		},
		{
			name:   "only 5m detail keeps the unclassified 60 on 5m",
			tokens: UsageTokens{CacheCreationTokens: 100, CacheCreation5mTokens: 40},
			want:   100 * test5mPrice,
		},
		{
			name:   "only 1h detail puts the unclassified 40 on 5m",
			tokens: UsageTokens{CacheCreationTokens: 100, CacheCreation1hTokens: 60},
			want:   40*test5mPrice + 60*test1hPrice,
		},
		{
			name:   "both details present keep their split and allocate the remainder",
			tokens: UsageTokens{CacheCreationTokens: 100, CacheCreation5mTokens: 40, CacheCreation1hTokens: 30},
			want:   70*test5mPrice + 30*test1hPrice,
		},
		{
			name:   "no aggregate leaves reported details untouched",
			tokens: UsageTokens{CacheCreation5mTokens: 40},
			want:   40 * test5mPrice,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := bs.computeCacheCreationCost(pricing, tc.tokens, 1e-6, 1)
			require.InDelta(t, tc.want, got, 1e-12)
		})
	}
}

// 不变量：只要上游给了聚合值，计费的 token 总数就必须等于聚合值（不许漏任何一份）。
// 用「5m 与 1h 同价」的价卡把总数从金额里反推出来，不依赖新符号。
func TestComputeCacheCreationCost_BillsEveryAggregateToken(t *testing.T) {
	bs := newCacheCreationTestBilling()
	pricing := &ModelPricing{
		SupportsCacheBreakdown: true,
		CacheCreation5mPrice:   1e-6,
		CacheCreation1hPrice:   1e-6,
	}

	for aggregate := 1; aggregate <= 20; aggregate++ {
		for five := 0; five <= aggregate; five++ {
			for hour := 0; hour <= aggregate-five; hour++ {
				tokens := UsageTokens{
					CacheCreationTokens:   aggregate,
					CacheCreation5mTokens: five,
					CacheCreation1hTokens: hour,
				}
				got := bs.computeCacheCreationCost(pricing, tokens, 1e-6, 1)
				require.InDelta(t, float64(aggregate), got/1e-6, 1e-12,
					"aggregate=%d 5m=%d 1h=%d 计价 token 总数必须等于聚合值", aggregate, five, hour)
			}
		}
	}
}

// TTL 覆盖：上游显式给了聚合值时以聚合值为准，不能只覆盖明细那部分。
func TestApplyCacheTTLOverride_PrefersExplicitAggregate(t *testing.T) {
	cases := []struct {
		name       string
		usage      ClaudeUsage
		target     string
		want5m     int
		want1h     int
		wantChange bool
	}{
		{
			name:       "partial 1h detail with aggregate 100",
			usage:      ClaudeUsage{CacheCreationInputTokens: 100, CacheCreation1hTokens: 30},
			target:     "1h",
			want5m:     0,
			want1h:     100,
			wantChange: true,
		},
		{
			name:       "no aggregate present keeps detail total",
			usage:      ClaudeUsage{CacheCreation5mTokens: 40},
			target:     "1h",
			want5m:     0,
			want1h:     40,
			wantChange: true,
		},
		{
			name:       "already all 5m is a no-op",
			usage:      ClaudeUsage{CacheCreationInputTokens: 50, CacheCreation5mTokens: 50},
			target:     "5m",
			want5m:     50,
			want1h:     0,
			wantChange: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			usage := tc.usage
			changed := applyCacheTTLOverride(&usage, tc.target)
			require.Equal(t, tc.wantChange, changed)
			require.Equal(t, tc.want5m, usage.CacheCreation5mTokens)
			require.Equal(t, tc.want1h, usage.CacheCreation1hTokens)
		})
	}
}

// 不变量（比具体数字更防回归）：
//   - 无明细 ≡ 明细全在 5m
//   - 部分明细的费用不得低于「无明细」（任何回到 $0 的实现都会踩这条）
//   - 明细超过聚合时按比例归一，总量恒等于聚合
//   - 负明细被钳到 0，不产生负费用
func TestCacheCreationCost_Invariants(t *testing.T) {
	bs := newCacheCreationTestBilling()
	pricing := breakdownPricing()

	for _, n := range []int{1, 40, 100, 1000} {
		noDetail := bs.computeCacheCreationCost(pricing, UsageTokens{CacheCreationTokens: n}, test5mPrice, 1)
		all5m := bs.computeCacheCreationCost(pricing, UsageTokens{CacheCreationTokens: n, CacheCreation5mTokens: n}, test5mPrice, 1)
		require.InDelta(t, noDetail, all5m, 1e-12, "n=%d 无明细必须等价于全 5m", n)

		partial := bs.computeCacheCreationCost(pricing, UsageTokens{CacheCreationTokens: n, CacheCreation5mTokens: n / 2}, test5mPrice, 1)
		require.GreaterOrEqual(t, partial, noDetail, "n=%d 部分明细不得低于无明细", n)
	}

	oversized := UsageTokens{CacheCreationTokens: 120, CacheCreation5mTokens: 80, CacheCreation1hTokens: 160}
	require.InDelta(t, 40*test5mPrice+80*test1hPrice,
		bs.computeCacheCreationCost(pricing, oversized, test5mPrice, 1), 1e-12)

	negative := UsageTokens{CacheCreationTokens: 100, CacheCreation5mTokens: -5}
	require.InDelta(t, 100*test5mPrice, bs.computeCacheCreationCost(pricing, negative, test5mPrice, 1), 1e-12)
}

// 两个收费点必须是同一套算法：computeCacheCreationCost（成交价）与
// calculateTokenStatsCost（账号统计成本）。共用 allocateCacheCreationBillingTokens；
// 谁再复制一份算法，这条立刻红。
func TestCacheCreationBillingSitesAgree(t *testing.T) {
	bs := newCacheCreationTestBilling()
	pricing := breakdownPricing()
	channelPricing := &ChannelModelPricing{
		CacheWritePrice:   floatPtr(test5mPrice),
		CacheWrite1hPrice: floatPtr(test1hPrice),
	}

	// 每例同时钉死绝对金额：只比两处相等会在「两处一起少收」时骗绿。
	cases := []struct {
		tokens UsageTokens
		want   float64
	}{
		{UsageTokens{CacheCreationTokens: 100}, 100 * test5mPrice},
		{UsageTokens{CacheCreationTokens: 100, CacheCreation5mTokens: 40}, 100 * test5mPrice},
		{UsageTokens{CacheCreationTokens: 100, CacheCreation1hTokens: 60}, 40*test5mPrice + 60*test1hPrice},
		{UsageTokens{CacheCreationTokens: 100, CacheCreation5mTokens: 40, CacheCreation1hTokens: 30}, 40*test5mPrice + 30*test1hPrice + 30*test5mPrice},
		{UsageTokens{CacheCreationTokens: 120, CacheCreation5mTokens: 80, CacheCreation1hTokens: 160}, 40*test5mPrice + 80*test1hPrice},
		{UsageTokens{CacheCreationTokens: 100, CacheCreation5mTokens: -5}, 100 * test5mPrice},
		{UsageTokens{CacheCreation5mTokens: 40}, 40 * test5mPrice},
	}
	for i, tc := range cases {
		got := bs.computeCacheCreationCost(pricing, tc.tokens, test5mPrice, 1)
		require.InDelta(t, tc.want, got, 1e-12, "case %d: 成交价金额", i)
		total := calculateTokenStatsCost(channelPricing, tc.tokens)
		require.NotNil(t, total, "case %d", i)
		require.InDelta(t, got, *total, 1e-12, "case %d: 两处收费点必须同值", i)
	}
}
