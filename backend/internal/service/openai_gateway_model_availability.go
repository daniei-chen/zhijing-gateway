package service

import (
	"context"
	"strings"
	"time"

	"github.com/daniei-chen/zhijing-gateway/internal/config"
)

// DiagnoseModelAvailabilityForPlatform reports whether the requested model
// is configured to be served by any persistently eligible OpenAI-compatible
// account in the group for the given platform (e.g. PlatformOpenAI,
// PlatformGrok). The platform scopes the candidate pool so distinct
// OpenAI-compatible platforms do not cross-contaminate diagnosis results.
// The query bypasses scheduler snapshots and ignores transient runtime state.
//
// Safe to call on the error path: returns {true,true} on any internal
// failure or when the inputs preclude meaningful diagnosis (empty model,
// nil service), so callers stay on the 503 fallback branch.
func (s *OpenAIGatewayService) DiagnoseModelAvailabilityForPlatform(
	ctx context.Context,
	groupID *int64,
	requestedModel string,
	platform string,
) ModelAvailabilityDiagnosis {
	if s == nil {
		return ModelAvailabilityDiagnosis{HasAccountsInPool: true, HasModelSupport: true}
	}
	requestedModel = strings.TrimSpace(requestedModel)
	if requestedModel == "" {
		return ModelAvailabilityDiagnosis{HasAccountsInPool: true, HasModelSupport: true}
	}
	if s.accountRepo == nil {
		return ModelAvailabilityDiagnosis{HasAccountsInPool: true, HasModelSupport: true}
	}

	platform = NormalizeOpenAICompatiblePlatform(platform)
	queryGroupID := groupID
	includeGrouped := false
	if s.cfg != nil && s.cfg.RunMode == config.RunModeSimple {
		queryGroupID = nil
		includeGrouped = true
	}
	key := modelAvailabilityDiagnosisCacheKey{
		platform: platform,
		model:    requestedModel,
		noGroup:  queryGroupID == nil,
		grouped:  includeGrouped,
	}
	if queryGroupID != nil {
		key.groupID = *queryGroupID
	}
	return s.modelAvailabilityDiagCache.getOrLoad(key, func() (ModelAvailabilityDiagnosis, bool) {
		accounts, err := s.accountRepo.ListModelAvailabilityCandidates(
			ctx,
			queryGroupID,
			[]string{platform},
			includeGrouped,
		)
		if err != nil {
			// Keep the conservative 503 fallback on lookup failures and let the
			// next request retry the database instead of caching the failure.
			return ModelAvailabilityDiagnosis{HasAccountsInPool: true, HasModelSupport: true}, false
		}

		diag := ModelAvailabilityDiagnosis{}
		var earliestRecovery time.Duration
		hasUncooledCandidate := false
		for i := range accounts {
			diag.HasAccountsInPool = true
			if isRetiredOpenAISubscriptionModel(&accounts[i], resolveOpenAIAccountUpstreamModelForRequest(&accounts[i], requestedModel, false)) {
				diag.HasRetiredSubscriptionModel = true
			}
			if accounts[i].IsModelSupported(requestedModel) {
				diag.HasModelSupport = true
				if remaining := accountCooldownRemaining(ctx, &accounts[i], requestedModel); remaining > 0 {
					if earliestRecovery == 0 || remaining < earliestRecovery {
						earliestRecovery = remaining
					}
				} else {
					hasUncooledCandidate = true
				}
			}
			recordAvailableModels(&diag, &accounts[i], platform)
		}
		finalizeAvailableModels(&diag)
		if hasUncooledCandidate {
			earliestRecovery = 0
		}
		diag.RetryAfterSeconds = ceilRetryAfterSeconds(earliestRecovery, DownstreamRetryAfterMaxSeconds(s.cfg))
		return diag, true
	})
}
