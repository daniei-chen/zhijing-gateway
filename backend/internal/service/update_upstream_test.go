package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type upstreamClientStub struct {
	GitHubReleaseClient
	latest func(context.Context, string) (*GitHubRelease, error)
	page   func(context.Context, string, int, int) ([]*GitHubRelease, bool, error)
}

func (c upstreamClientStub) FetchLatestRelease(ctx context.Context, repo string) (*GitHubRelease, error) {
	return c.latest(ctx, repo)
}

func (c upstreamClientStub) FetchReleasesPage(ctx context.Context, repo string, perPage, page int) ([]*GitHubRelease, bool, error) {
	return c.page(ctx, repo, perPage, page)
}

func TestUpstreamUpdateChecksOfficialStableReleaseAndCountsCompleteHistory(t *testing.T) {
	client := upstreamClientStub{
		latest: func(ctx context.Context, repo string) (*GitHubRelease, error) {
			require.Equal(t, "Wei-Shaw/sub2api", repo)
			deadline, ok := ctx.Deadline()
			require.True(t, ok)
			require.LessOrEqual(t, time.Until(deadline), upstreamFetchTimeout)
			return &GitHubRelease{TagName: "v0.2.30", HTMLURL: "https://example.invalid/"}, nil
		},
		page: func(_ context.Context, repo string, perPage, page int) ([]*GitHubRelease, bool, error) {
			require.Equal(t, "Wei-Shaw/sub2api", repo)
			require.Equal(t, 100, perPage)
			if page == 1 {
				return []*GitHubRelease{
					{TagName: "v0.2.30"},
					{TagName: "v0.2.29"},
					{TagName: "v0.2.25", Draft: true},
					{TagName: "v0.2.24", Prerelease: true},
					{TagName: "v0.2.23-beta"},
					{TagName: "v0.2.22+linux"},
					{TagName: "v0.2.27"},
				}, true, nil
			}
			require.Equal(t, 2, page)
			return []*GitHubRelease{
				{TagName: "v0.2.28"},
				{TagName: "v0.2.23"},
				{TagName: "v0.2.20"},
				nil,
			}, false, nil
		},
	}

	got := NewUpstreamUpdateService(client).Check(context.Background(), false)
	require.Equal(t, "v0.2.27", got.BaselineVersion)
	require.Equal(t, "v0.2.30", got.LatestVersion)
	require.Equal(t, "behind", got.Status)
	require.Equal(t, "https://github.com/Wei-Shaw/sub2api/releases/tag/v0.2.30", got.HTMLURL)
	require.NotNil(t, got.ReleaseGap)
	require.Equal(t, 3, *got.ReleaseGap)
	require.False(t, got.Stale)
}

func TestUpstreamUpdateWithholdsUnverifiedGap(t *testing.T) {
	for _, tc := range []struct {
		name     string
		releases []*GitHubRelease
		hasNext  bool
		err      error
		calls    int
	}{
		{name: "baseline absent", releases: []*GitHubRelease{{TagName: "v0.2.30"}}, calls: 1},
		{name: "latest absent", releases: []*GitHubRelease{{TagName: "v0.2.27"}, {TagName: "v0.2.30", Draft: true}}, calls: 1},
		{name: "list unavailable", err: errors.New("api returned 429"), calls: 1},
		{name: "page budget exhausted", releases: []*GitHubRelease{{TagName: "v0.2.27"}, {TagName: "v0.2.30"}}, hasNext: true, calls: upstreamMaxReleasePages},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := upstreamClientStub{
				latest: func(context.Context, string) (*GitHubRelease, error) {
					return &GitHubRelease{TagName: "v0.2.30"}, nil
				},
				page: func(context.Context, string, int, int) ([]*GitHubRelease, bool, error) {
					calls++
					return tc.releases, tc.hasNext, tc.err
				},
			}
			got := NewUpstreamUpdateService(client).Check(context.Background(), false)
			require.Equal(t, tc.calls, calls)
			require.Equal(t, "behind", got.Status)
			require.Equal(t, "v0.2.30", got.LatestVersion)
			require.Nil(t, got.ReleaseGap)
		})
	}
}

func TestUpstreamUpdateDoesNotUseDraftsOrNonReleaseTags(t *testing.T) {
	for _, tc := range []struct {
		name   string
		latest *GitHubRelease
		status string
	}{
		{name: "baseline ahead", latest: &GitHubRelease{TagName: "v0.2.9"}, status: "baseline_ahead"},
		{name: "aligned", latest: &GitHubRelease{TagName: "v0.2.27"}, status: "aligned"},
		{name: "draft", latest: &GitHubRelease{TagName: "v0.2.30", Draft: true}, status: "unavailable"},
		{name: "prerelease", latest: &GitHubRelease{TagName: "v0.2.30", Prerelease: true}, status: "unavailable"},
		{name: "beta tag", latest: &GitHubRelease{TagName: "v0.2.30-beta"}, status: "unavailable"},
		{name: "nonrelease", latest: &GitHubRelease{TagName: "latest"}, status: "unavailable"},
		{name: "short version", latest: &GitHubRelease{TagName: "v0.3"}, status: "unavailable"},
		{name: "no release", status: "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := upstreamClientStub{latest: func(context.Context, string) (*GitHubRelease, error) {
				return tc.latest, nil
			}}
			got := NewUpstreamUpdateService(client).Check(context.Background(), false)
			require.Equal(t, "v0.2.27", got.BaselineVersion)
			require.Equal(t, tc.status, got.Status)
			if tc.status == "aligned" {
				require.NotNil(t, got.ReleaseGap)
				require.Zero(t, *got.ReleaseGap)
			} else {
				require.Nil(t, got.ReleaseGap)
			}
			if tc.status == "unavailable" {
				require.Empty(t, got.LatestVersion)
				require.Empty(t, got.HTMLURL)
				require.False(t, got.Stale)
			}
		})
	}
}

func TestUpstreamUpdateCachesWithBoundedStaleFallbackAndRetryDelay(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1000, 0)
	calls := 0
	release := &GitHubRelease{TagName: "v0.2.27"}
	var fetchErr error
	svc := NewUpstreamUpdateService(upstreamClientStub{
		latest: func(context.Context, string) (*GitHubRelease, error) {
			calls++
			return release, fetchErr
		},
	})
	svc.now = func() time.Time { return now }

	got := svc.Check(ctx, false)
	require.Equal(t, "aligned", got.Status)
	require.Equal(t, 1, calls)
	*got.ReleaseGap = 900
	cached := svc.Check(ctx, false)
	require.Zero(t, *cached.ReleaseGap, "callers cannot change the cached count")
	require.False(t, cached.Stale)
	require.Equal(t, 1, calls)

	fetchErr = errors.New("upstream blocked")
	stale := svc.Check(ctx, true)
	require.Equal(t, "aligned", stale.Status)
	require.True(t, stale.Stale)
	require.Equal(t, 2, calls)
	require.True(t, svc.Check(ctx, true).Stale)
	require.True(t, svc.Check(ctx, false).Stale)
	require.Equal(t, 2, calls, "error throttling applies to both checks")

	now = now.Add(upstreamRetryDelay)
	fetchErr = nil
	got = svc.Check(ctx, false)
	require.False(t, got.Stale)
	require.Equal(t, 3, calls)

	now = now.Add(upstreamCacheTTL)
	fetchErr = errors.New("upstream blocked")
	require.True(t, svc.Check(ctx, false).Stale)
	require.Equal(t, 4, calls)

	now = now.Add(upstreamMaxStaleAge)
	got = svc.Check(ctx, false)
	require.Equal(t, "unavailable", got.Status)
	require.Empty(t, got.LatestVersion)
	require.Equal(t, 5, calls)
	require.Equal(t, "unavailable", svc.Check(ctx, true).Status)
	require.Equal(t, 5, calls)
}

func TestUpstreamUpdateBacksOffWhenOnlyPagingFails(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1000, 0)
	pageCalls := 0
	svc := NewUpstreamUpdateService(upstreamClientStub{
		latest: func(context.Context, string) (*GitHubRelease, error) {
			return &GitHubRelease{TagName: "v0.2.30"}, nil
		},
		page: func(context.Context, string, int, int) ([]*GitHubRelease, bool, error) {
			pageCalls++
			return nil, false, errors.New("api returned 429")
		},
	})
	svc.now = func() time.Time { return now }

	first := svc.Check(ctx, false)
	require.Equal(t, "behind", first.Status)
	require.False(t, first.Stale)
	require.Nil(t, first.ReleaseGap)
	require.Equal(t, first, svc.Check(ctx, true))
	require.Equal(t, 1, pageCalls)

	now = now.Add(upstreamRetryDelay)
	require.Equal(t, first, svc.Check(ctx, true))
	require.Equal(t, 2, pageCalls)
}

type upstreamWaiterContext struct {
	context.Context
	waiting chan struct{}
}

func (ctx upstreamWaiterContext) Done() <-chan struct{} {
	select {
	case ctx.waiting <- struct{}{}:
	default:
	}
	return ctx.Context.Done()
}

func TestUpstreamUpdateCoalescesConcurrentForcedChecks(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	fetched := make(chan struct{})
	unblock := make(chan struct{})
	var calls atomic.Int32
	client := upstreamClientStub{
		latest: func(ctx context.Context, _ string) (*GitHubRelease, error) {
			if calls.Add(1) == 1 {
				close(fetched)
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-unblock:
				return &GitHubRelease{TagName: "v0.2.27"}, nil
			}
		},
	}
	svc := NewUpstreamUpdateService(client)
	first := make(chan UpstreamUpdateInfo, 1)
	go func() { first <- svc.Check(ctx, true) }()
	select {
	case <-fetched:
	case <-ctx.Done():
		t.Fatal("initial check did not reach GitHub client")
	}

	waiting := make(chan struct{}, 1)
	second := make(chan UpstreamUpdateInfo, 1)
	go func() { second <- svc.Check(upstreamWaiterContext{Context: ctx, waiting: waiting}, true) }()
	select {
	case <-waiting:
	case <-ctx.Done():
		t.Fatal("concurrent check did not wait for the in-flight lookup")
	}
	close(unblock)
	require.Equal(t, "aligned", (<-first).Status)
	require.Equal(t, "aligned", (<-second).Status)
	require.EqualValues(t, 1, calls.Load())
}
