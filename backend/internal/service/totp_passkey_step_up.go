package service

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type passkeyStepUpConfig struct {
	enabled  bool
	passkeys *PasskeyService
}

// passkeyStepUpGrantStore keeps grants issued by WebAuthn separate from legacy
// TOTP grants, including when the same session was verified before rollout.
type passkeyStepUpGrantStore interface {
	SetPasskeyStepUpGrant(ctx context.Context, userID int64, sessionID string, ttl time.Duration) error
	HasPasskeyStepUpGrant(ctx context.Context, userID int64, sessionID string) (bool, error)
}

// ConfigurePasskeyStepUp must run during dependency assembly, before serving
// requests. Enabling the mode without dependencies fails closed at the gate.
func (s *TotpService) ConfigurePasskeyStepUp(passkeys *PasskeyService, enabled bool) {
	s.passkeyStepUp = passkeyStepUpConfig{enabled: enabled, passkeys: passkeys}
}

func (s *TotpService) PasskeyStepUpEnabled() bool {
	return s != nil && s.passkeyStepUp.enabled
}

func (s *TotpService) HasPasskeyStepUpCredentials(ctx context.Context, userID int64) (bool, error) {
	if !s.PasskeyStepUpEnabled() || s.passkeyStepUp.passkeys == nil {
		return false, ErrPasskeysDisabled
	}
	return s.passkeyStepUp.passkeys.HasCredentials(ctx, userID)
}

func (s *TotpService) HasPasskeyStepUpGrant(ctx context.Context, userID int64, sessionID string) (bool, error) {
	if !s.PasskeyStepUpEnabled() || strings.TrimSpace(sessionID) == "" {
		return false, nil
	}
	store, ok := s.cache.(passkeyStepUpGrantStore)
	if !ok {
		return false, fmt.Errorf("passkey step-up grant store unavailable")
	}
	return store.HasPasskeyStepUpGrant(ctx, userID, sessionID)
}

// VerifyPasskeyStepUp consumes a purpose-bound assertion before granting the
// current session a short verification window. The caller must first verify
// that sessionID came from the current interactive browser session.
func (s *TotpService) VerifyPasskeyStepUp(ctx context.Context, userID int64, sessionID, sessionToken string, request *http.Request) (time.Duration, error) {
	if !s.PasskeyStepUpEnabled() || s.passkeyStepUp.passkeys == nil {
		return 0, ErrPasskeysDisabled
	}
	store, ok := s.cache.(passkeyStepUpGrantStore)
	if !ok {
		return 0, fmt.Errorf("passkey step-up grant store unavailable")
	}
	if _, err := s.passkeyStepUp.passkeys.FinishAssertion(ctx, userID, sessionID, PasskeyPurposeStepUp, sessionToken, request); err != nil {
		return 0, err
	}
	if err := store.SetPasskeyStepUpGrant(ctx, userID, sessionID, StepUpGrantTTL); err != nil {
		return 0, fmt.Errorf("store passkey step-up grant: %w", err)
	}
	return StepUpGrantTTL, nil
}

// FinishPasskeyAuditClear consumes a fresh audit-clear proof. It does not issue
// a reusable step-up grant; clearing the audit log again requires a new proof.
func (s *TotpService) FinishPasskeyAuditClear(ctx context.Context, userID int64, sessionID, sessionToken string, request *http.Request) error {
	if !s.PasskeyStepUpEnabled() || s.passkeyStepUp.passkeys == nil {
		return ErrPasskeysDisabled
	}
	_, err := s.passkeyStepUp.passkeys.FinishAssertion(ctx, userID, sessionID, PasskeyPurposeAuditClear, sessionToken, request)
	return err
}
