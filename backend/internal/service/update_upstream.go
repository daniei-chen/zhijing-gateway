package service

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

const (
	upstreamRepository      = "Wei-Shaw/sub2api"
	upstreamBaselineVersion = "v0.2.27"
	upstreamFetchTimeout    = 6 * time.Second
	upstreamCacheTTL        = 20 * time.Minute
	upstreamMaxStaleAge     = 24 * time.Hour
	upstreamRetryDelay      = 2 * time.Minute
	upstreamReleasePageSize = 100
	upstreamMaxReleasePages = 3
)

// UpstreamUpdateInfo compares the fork's documented baseline to Sub2API's
// official stable release. It never participates in local update or rollback.
type UpstreamUpdateInfo struct {
	BaselineVersion string `json:"baseline_version"`
	LatestVersion   string `json:"latest_version,omitempty"`
	Status          string `json:"status"`
	ReleaseGap      *int   `json:"release_gap,omitempty"`
	HTMLURL         string `json:"html_url,omitempty"`
	Stale           bool   `json:"stale,omitempty"`
}

type upstreamReleasePager interface {
	FetchReleasesPage(ctx context.Context, repo string, perPage, page int) (releases []*GitHubRelease, hasNext bool, err error)
}

// UpstreamUpdateService has its own bounded cache and coalesces concurrent
// checks. The GitHub client shares the existing proxy and API auth configuration.
type UpstreamUpdateService struct {
	client GitHubReleaseClient
	now    func() time.Time

	mu         sync.Mutex
	result     UpstreamUpdateInfo
	checkedAt  time.Time
	retryAfter time.Time
	inFlight   chan struct{}
}

func NewUpstreamUpdateService(client GitHubReleaseClient) *UpstreamUpdateService {
	return &UpstreamUpdateService{client: client, now: time.Now}
}

func unavailableUpstreamUpdate() UpstreamUpdateInfo {
	return UpstreamUpdateInfo{BaselineVersion: upstreamBaselineVersion, Status: "unavailable"}
}

func (s *UpstreamUpdateService) Check(ctx context.Context, force bool) UpstreamUpdateInfo {
	if s == nil || s.client == nil {
		return unavailableUpstreamUpdate()
	}

	s.mu.Lock()
	now := s.now()
	fresh := !s.checkedAt.IsZero() && now.Before(s.checkedAt.Add(upstreamCacheTTL)) && !s.result.Stale
	if (!force && fresh) || now.Before(s.retryAfter) || ctx.Err() != nil {
		info := s.snapshot(now)
		s.mu.Unlock()
		return info
	}
	if inFlight := s.inFlight; inFlight != nil {
		s.mu.Unlock()
		select {
		case <-inFlight:
		case <-ctx.Done():
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.snapshot(s.now())
	}
	finished := make(chan struct{})
	s.inFlight = finished
	s.mu.Unlock()

	fetchCtx, cancel := context.WithTimeout(ctx, upstreamFetchTimeout)
	fetched, fetchErr := s.fetch(fetchCtx)
	cancel()

	s.mu.Lock()
	defer s.mu.Unlock()
	now = s.now()
	if fetched.Status != "unavailable" {
		s.result = fetched
		s.checkedAt = now
		s.retryAfter = time.Time{}
	} else if ctx.Err() == nil {
		s.result.Stale = true
	}
	// A canceled caller should not suppress subsequent requests. GitHub and
	// local budget failures do suppress retries, including forced checks.
	if (fetchErr != nil || fetched.Status == "unavailable") && ctx.Err() == nil {
		s.retryAfter = now.Add(upstreamRetryDelay)
	}
	s.inFlight = nil
	close(finished)
	info := s.snapshot(now)
	if fetched.Status == "unavailable" && info.Status != "unavailable" {
		info.Stale = true
	}
	return info
}

// snapshot is called with mu held. Copy the optional count for each caller.
func (s *UpstreamUpdateService) snapshot(now time.Time) UpstreamUpdateInfo {
	if s.checkedAt.IsZero() || !now.Before(s.checkedAt.Add(upstreamMaxStaleAge)) {
		return unavailableUpstreamUpdate()
	}
	info := s.result
	info.Stale = info.Stale || !now.Before(s.checkedAt.Add(upstreamCacheTTL))
	if info.ReleaseGap != nil {
		gap := *info.ReleaseGap
		info.ReleaseGap = &gap
	}
	return info
}

func (s *UpstreamUpdateService) fetch(ctx context.Context) (UpstreamUpdateInfo, error) {
	release, err := s.client.FetchLatestRelease(ctx, upstreamRepository)
	if err != nil {
		return unavailableUpstreamUpdate(), err
	}
	latest := stableUpstreamVersion(release)
	if latest == "" {
		return unavailableUpstreamUpdate(), nil
	}
	info := UpstreamUpdateInfo{
		BaselineVersion: upstreamBaselineVersion,
		LatestVersion:   latest,
		HTMLURL:         "https://github.com/" + upstreamRepository + "/releases/tag/" + url.PathEscape(release.TagName),
	}
	switch semver.Compare(upstreamBaselineVersion, latest) {
	case -1:
		info.Status = "behind"
		info.ReleaseGap, err = s.releaseGap(ctx, latest)
	case 0:
		info.Status = "aligned"
		gap := 0
		info.ReleaseGap = &gap
	default:
		info.Status = "baseline_ahead"
	}
	return info, err
}

func stableUpstreamVersion(release *GitHubRelease) string {
	if release == nil || release.Draft || release.Prerelease {
		return ""
	}
	version := release.TagName
	if !strings.HasPrefix(version, "v") {
		version = "v" + version
	}
	if !semver.IsValid(version) || semver.Prerelease(version) != "" {
		return ""
	}
	// x/mod accepts shorthand v1 and v1.2. Count full release versions only.
	if strings.Count(strings.TrimSuffix(version, semver.Build(version)), ".") != 2 {
		return ""
	}
	return semver.Canonical(version)
}

func (s *UpstreamUpdateService) releaseGap(ctx context.Context, latest string) (*int, error) {
	pager, ok := s.client.(upstreamReleasePager)
	if !ok {
		return nil, nil
	}
	seen := make(map[string]struct{})
	for page := 1; page <= upstreamMaxReleasePages; page++ {
		releases, hasNext, err := pager.FetchReleasesPage(ctx, upstreamRepository, upstreamReleasePageSize, page)
		if err != nil {
			return nil, err
		}
		for _, release := range releases {
			version := stableUpstreamVersion(release)
			if version != "" {
				seen[version] = struct{}{}
			}
		}
		if hasNext {
			continue
		}
		if _, found := seen[upstreamBaselineVersion]; !found {
			return nil, nil
		}
		if _, found := seen[latest]; !found {
			return nil, nil
		}
		gap := 0
		for version := range seen {
			if semver.Compare(version, upstreamBaselineVersion) > 0 && semver.Compare(version, latest) <= 0 {
				gap++
			}
		}
		return &gap, nil
	}
	return nil, nil
}
