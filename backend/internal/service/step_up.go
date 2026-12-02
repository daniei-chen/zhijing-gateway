package service

import (
	"context"
	"net/http"
	"strings"
	"time"

	infraerrors "github.com/daniei-chen/zhijing-gateway/internal/pkg/errors"
)

const (
	StepUpGrantTTL         = 15 * time.Minute
	stepUpPasswordAttempts = 5
	stepUpPasswordWindow   = 15 * time.Minute
)

var (
	errStepUpUnavailable = infraerrors.ServiceUnavailable("STEP_UP_UNAVAILABLE", "Account verification is unavailable")
	errStepUpRateLimited = infraerrors.TooManyRequests("STEP_UP_TOO_MANY_ATTEMPTS", "Too many attempts. Try again later")
	errStepUpPassword    = infraerrors.Forbidden("STEP_UP_INVALID_PASSWORD", "The current password is incorrect")
)

type StepUpCache interface {
	AllowPasswordAttempt(ctx context.Context, userID int64, limit int, window time.Duration) (bool, error)
	ClearPasswordAttempts(ctx context.Context, userID int64) error
	SetPasswordGrant(ctx context.Context, userID int64, sessionID string, ttl time.Duration) error
	HasPasswordGrant(ctx context.Context, userID int64, sessionID string) (bool, error)
	SetPasskeyStepUpGrant(ctx context.Context, userID int64, sessionID string, ttl time.Duration) error
	HasPasskeyStepUpGrant(ctx context.Context, userID int64, sessionID string) (bool, error)
}

type StepUpService struct {
	users    UserRepository
	cache    StepUpCache
	passkeys *PasskeyService
}

func NewStepUpService(users UserRepository, cache StepUpCache, passkeys *PasskeyService) *StepUpService {
	return &StepUpService{users: users, cache: cache, passkeys: passkeys}
}

// VerifyPassword checks the current account password. Use it directly for
// operations that require a new proof each time.
func (s *StepUpService) VerifyPassword(ctx context.Context, userID int64, password string) error {
	if s == nil || s.cache == nil || s.users == nil {
		return errStepUpUnavailable
	}
	if password == "" {
		return ErrPasswordRequired
	}
	allowed, err := s.cache.AllowPasswordAttempt(ctx, userID, stepUpPasswordAttempts, stepUpPasswordWindow)
	if err != nil {
		return errStepUpUnavailable.WithCause(err)
	}
	if !allowed {
		return errStepUpRateLimited
	}
	user, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return errStepUpUnavailable.WithCause(err)
	}
	if user == nil || !user.IsActive() {
		return errStepUpPassword
	}
	if user.PasskeyRequired {
		return ErrPasskeyLoginRequired
	}
	if !user.CheckPassword(password) {
		return errStepUpPassword
	}
	if err := s.cache.ClearPasswordAttempts(ctx, userID); err != nil {
		return errStepUpUnavailable.WithCause(err)
	}
	return nil
}

func (s *StepUpService) VerifyPasswordStepUp(ctx context.Context, userID int64, sessionID, password string) (time.Duration, error) {
	if strings.TrimSpace(sessionID) == "" {
		return 0, infraerrors.Forbidden("STEP_UP_SESSION_REQUIRED", "Sign in again to verify this operation")
	}
	if err := s.VerifyPassword(ctx, userID, password); err != nil {
		return 0, err
	}
	if err := s.cache.SetPasswordGrant(ctx, userID, sessionID, StepUpGrantTTL); err != nil {
		return 0, errStepUpUnavailable.WithCause(err)
	}
	return StepUpGrantTTL, nil
}

func (s *StepUpService) HasStepUpGrant(ctx context.Context, userID int64, sessionID string) (bool, error) {
	if s == nil || s.cache == nil {
		return false, errStepUpUnavailable
	}
	if strings.TrimSpace(sessionID) == "" {
		return false, nil
	}
	granted, err := s.cache.HasPasskeyStepUpGrant(ctx, userID, sessionID)
	if err != nil || granted {
		return granted, err
	}
	return s.cache.HasPasswordGrant(ctx, userID, sessionID)
}

func (s *StepUpService) HasPasskeyStepUpGrant(ctx context.Context, userID int64, sessionID string) (bool, error) {
	if s == nil || s.cache == nil {
		return false, errStepUpUnavailable
	}
	if strings.TrimSpace(sessionID) == "" {
		return false, nil
	}
	return s.cache.HasPasskeyStepUpGrant(ctx, userID, sessionID)
}

// VerifyPasskeyStepUp consumes an assertion bound to the current browser
// session before granting a short verification window.
func (s *StepUpService) VerifyPasskeyStepUp(ctx context.Context, userID int64, sessionID, sessionToken string, request *http.Request) (time.Duration, error) {
	if s == nil || s.cache == nil || s.passkeys == nil {
		return 0, ErrPasskeysDisabled
	}
	if _, err := s.passkeys.FinishAssertion(ctx, userID, sessionID, PasskeyPurposeStepUp, sessionToken, request); err != nil {
		return 0, err
	}
	if err := s.cache.SetPasskeyStepUpGrant(ctx, userID, sessionID, StepUpGrantTTL); err != nil {
		return 0, errStepUpUnavailable.WithCause(err)
	}
	return StepUpGrantTTL, nil
}

func (s *StepUpService) FinishPasskeyAuditClear(ctx context.Context, userID int64, sessionID, sessionToken string, request *http.Request) error {
	if s == nil || s.passkeys == nil {
		return ErrPasskeysDisabled
	}
	_, err := s.passkeys.FinishAssertion(ctx, userID, sessionID, PasskeyPurposeAuditClear, sessionToken, request)
	return err
}
