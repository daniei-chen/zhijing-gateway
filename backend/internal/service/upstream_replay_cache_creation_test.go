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
