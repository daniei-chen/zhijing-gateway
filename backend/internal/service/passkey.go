package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/daniei-chen/zhijing-gateway/internal/config"
	infraerrors "github.com/daniei-chen/zhijing-gateway/internal/pkg/errors"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

const (
	passkeySessionRegistration          = "registration"
	passkeySessionMigrationRegistration = "totp-migration-registration"
	passkeySessionVerifiedRegistration  = "verified-registration"
	passkeySessionLogin                 = "login"
	passkeySessionTTL                   = 5 * time.Minute
	defaultPasskeyName                  = "Passkey"
	maxPasskeyNameLength                = 100

	PasskeyPurposeStepUp        = "step-up"
	PasskeyPurposeAuditClear    = "audit-clear"
	PasskeyPurposeTotpMigration = "totp-migration"
)

var (
	ErrPasskeysDisabled       = infraerrors.Forbidden("PASSKEY_DISABLED", "passkey authentication is not enabled")
	ErrPasskeyNotFound        = infraerrors.NotFound("PASSKEY_NOT_FOUND", "passkey not found")
	ErrPasskeyExists          = infraerrors.Conflict("PASSKEY_ALREADY_EXISTS", "this passkey is already registered")
	ErrPasskeySession         = infraerrors.BadRequest("PASSKEY_SESSION_INVALID", "passkey session is invalid or expired")
	ErrPasskeyVerify          = infraerrors.Unauthorized("PASSKEY_VERIFICATION_FAILED", "passkey verification failed")
	ErrPasskeyAssertion       = infraerrors.Forbidden("PASSKEY_VERIFICATION_FAILED", "passkey verification failed")
	ErrPasskeyRequired        = infraerrors.Forbidden("PASSKEY_REQUIRED", "register a passkey before verifying this operation")
	ErrPasskeyLastRequired    = infraerrors.Conflict("PASSKEY_LAST_REQUIRED", "this account must keep at least one passkey")
	ErrPasskeyManagementProof = infraerrors.Forbidden("PASSKEY_MANAGEMENT_PROOF_REQUIRED", "verify with a passkey to manage this account's credentials")
)

// PasskeyCredentialRecord is the persistence representation used by the
// WebAuthn service. Credential contains the complete WebAuthn credential record
// so future library versions can continue to validate and update it.
type PasskeyCredentialRecord struct {
	ID                      int64
	UserID                  int64
	UserHandle              []byte
	Name                    string
	Credential              webauthn.Credential
	ExpectedPasskeyRequired bool // Creation precondition checked under the migration lock.
	LastUsedAt              *time.Time
	CreatedAt               time.Time
	UpdatedAt               time.Time
}

type PasskeyRepository interface {
	EnsureUserHandle(ctx context.Context, userID int64, candidate []byte) ([]byte, error)
	GetUserHandle(ctx context.Context, userID int64) ([]byte, error)
	GetByCredentialID(ctx context.Context, credentialID []byte) (*PasskeyCredentialRecord, error)
	ListByUserID(ctx context.Context, userID int64) ([]PasskeyCredentialRecord, error)
	Create(ctx context.Context, record *PasskeyCredentialRecord) (*PasskeyCredentialRecord, error)
	UpdateCredential(ctx context.Context, userID int64, credential *webauthn.Credential, usedAt time.Time) error
	Rename(ctx context.Context, userID, credentialID int64, name string) error
	Delete(ctx context.Context, userID, credentialID int64, expectedPasskeyRequired bool) error
	MigrateTotp(ctx context.Context, userID int64, expectedEncryptedTOTP string, credentialID []byte) error
}

type PasskeySession struct {
	Kind             string               `json:"kind"`
	UserID           int64                `json:"user_id,omitempty"`
	BrowserSessionID string               `json:"browser_session_id,omitempty"`
	WebAuthn         webauthn.SessionData `json:"webauthn"`
}

type PasskeySessionStore interface {
	Store(ctx context.Context, session *PasskeySession, ttl time.Duration) (string, error)
	Consume(ctx context.Context, token string) (*PasskeySession, error)
}

type PasskeyCredentialSummary struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	Backup     bool       `json:"backup"`
}

type passkeyUser struct {
	account     *User
	handle      []byte
	credentials []webauthn.Credential
}

func (u *passkeyUser) WebAuthnID() []byte {
	return u.handle
}

func (u *passkeyUser) WebAuthnName() string {
	return u.account.Email
}

func (u *passkeyUser) WebAuthnDisplayName() string {
	if name := strings.TrimSpace(u.account.Username); name != "" {
		return name
	}
	return u.account.Email
}

func (u *passkeyUser) WebAuthnCredentials() []webauthn.Credential {
	return u.credentials
}

type PasskeyService struct {
	enabled  bool
	webAuthn *webauthn.WebAuthn
	repo     PasskeyRepository
	sessions PasskeySessionStore
	userRepo UserRepository
}

func NewPasskeyService(
	cfg *config.Config,
	repo PasskeyRepository,
	sessions PasskeySessionStore,
	userRepo UserRepository,
) (*PasskeyService, error) {
	s := &PasskeyService{
		repo:     repo,
		sessions: sessions,
		userRepo: userRepo,
	}
	if cfg == nil || !cfg.WebAuthn.Enabled {
		return s, nil
	}

	instance, err := webauthn.New(&webauthn.Config{
		RPDisplayName: cfg.WebAuthn.RPDisplayName,
		RPID:          cfg.WebAuthn.RPID,
		RPOrigins:     cfg.WebAuthn.RPOrigins,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementRequired,
			UserVerification: protocol.VerificationRequired,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("initialize WebAuthn: %w", err)
	}
	s.enabled = true
	s.webAuthn = instance
	return s, nil
}

func (s *PasskeyService) Enabled() bool {
	return s != nil && s.enabled && s.webAuthn != nil
}

func (s *PasskeyService) requireEnabled() error {
	if !s.Enabled() {
		return ErrPasskeysDisabled
	}
	return nil
}

// verifyPasskeyPassword gates credential enrollment and revocation with the
// account password so a hijacked session cannot silently add or remove
// passkeys. The password is used instead of TOTP step-up so the guard also
// works on deployments without a TOTP encryption key configured.
func verifyPasskeyPassword(user *User, password string) error {
	if password == "" {
		return ErrPasswordRequired
	}
	if user == nil || !user.CheckPassword(password) {
		return ErrPasswordIncorrect
	}
	return nil
}

func (s *PasskeyService) BeginRegistration(
	ctx context.Context,
	userID int64,
	password string,
) (*protocol.CredentialCreation, string, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, "", err
	}
	user, err := s.activeUser(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	if user.PasskeyRequired {
		return nil, "", ErrPasskeyManagementProof
	}
	if err = verifyPasskeyPassword(user, password); err != nil {
		return nil, "", err
	}
	return s.beginRegistration(ctx, user, passkeySessionRegistration, "")
}

// BeginTotpMigrationRegistration starts passkey enrollment after its caller
// has verified the account's existing TOTP code for this browser session.
func (s *PasskeyService) BeginTotpMigrationRegistration(
	ctx context.Context, userID int64, browserSessionID string,
) (*protocol.CredentialCreation, string, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(browserSessionID) == "" {
		return nil, "", ErrPasskeySession
	}
	user, err := s.activeUser(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	if !user.TotpEnabled || user.TotpSecretEncrypted == nil {
		return nil, "", ErrTotpNotSetup
	}
	return s.beginRegistration(ctx, user, passkeySessionMigrationRegistration, browserSessionID)
}

// BeginVerifiedRegistration starts additional enrollment for an already
// migrated account. The caller must have checked a fresh passkey grant for
// the same browser session.
func (s *PasskeyService) BeginVerifiedRegistration(
	ctx context.Context, userID int64, browserSessionID string,
) (*protocol.CredentialCreation, string, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(browserSessionID) == "" {
		return nil, "", ErrPasskeySession
	}
	user, err := s.activeUser(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	if !user.PasskeyRequired {
		return nil, "", ErrPasskeyManagementProof
	}
	return s.beginRegistration(ctx, user, passkeySessionVerifiedRegistration, browserSessionID)
}

func (s *PasskeyService) beginRegistration(
	ctx context.Context, user *User, kind, browserSessionID string,
) (*protocol.CredentialCreation, string, error) {
	candidate := make([]byte, 32)
	if _, err := rand.Read(candidate); err != nil {
		return nil, "", fmt.Errorf("generate passkey user handle: %w", err)
	}
	handle, err := s.repo.EnsureUserHandle(ctx, user.ID, candidate)
	if err != nil {
		return nil, "", err
	}
	waUser, err := s.loadWebAuthnUser(ctx, user, handle)
	if err != nil {
		return nil, "", err
	}

	creation, session, err := s.webAuthn.BeginRegistration(
		waUser,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithExclusions(webauthn.Credentials(waUser.credentials).CredentialDescriptors()),
		webauthn.WithExtensions(webauthn.WithExtensionCredProps()),
	)
	if err != nil {
		return nil, "", fmt.Errorf("begin passkey registration: %w", err)
	}
	sessionToken, err := s.sessions.Store(ctx, &PasskeySession{
		Kind:             kind,
		UserID:           user.ID,
		BrowserSessionID: browserSessionID,
		WebAuthn:         *session,
	}, passkeySessionTTL)
	if err != nil {
		return nil, "", err
	}
	return creation, sessionToken, nil
}

func (s *PasskeyService) FinishRegistration(
	ctx context.Context,
	userID int64,
	sessionToken, name string,
	request *http.Request,
) (*PasskeyCredentialSummary, error) {
	return s.finishRegistration(ctx, userID, passkeySessionRegistration, "", sessionToken, name, request)
}

func (s *PasskeyService) FinishTotpMigrationRegistration(
	ctx context.Context, userID int64, browserSessionID, sessionToken, name string, request *http.Request,
) (*PasskeyCredentialSummary, error) {
	if strings.TrimSpace(browserSessionID) == "" {
		return nil, ErrPasskeySession
	}
	return s.finishRegistration(ctx, userID, passkeySessionMigrationRegistration, browserSessionID, sessionToken, name, request)
}

func (s *PasskeyService) FinishVerifiedRegistration(
	ctx context.Context, userID int64, browserSessionID, sessionToken, name string, request *http.Request,
) (*PasskeyCredentialSummary, error) {
	if strings.TrimSpace(browserSessionID) == "" {
		return nil, ErrPasskeySession
	}
	return s.finishRegistration(ctx, userID, passkeySessionVerifiedRegistration, browserSessionID, sessionToken, name, request)
}

func (s *PasskeyService) finishRegistration(
	ctx context.Context, userID int64, kind, browserSessionID, sessionToken, name string, request *http.Request,
) (*PasskeyCredentialSummary, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	session, err := s.consumeBoundSession(ctx, userID, kind, browserSessionID, sessionToken)
	if err != nil {
		return nil, err
	}
	user, err := s.activeUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	switch kind {
	case passkeySessionRegistration:
		if user.PasskeyRequired {
			return nil, ErrPasskeyManagementProof
		}
	case passkeySessionMigrationRegistration:
		if !user.TotpEnabled || user.TotpSecretEncrypted == nil {
			return nil, ErrTotpNotSetup
		}
	case passkeySessionVerifiedRegistration:
		if !user.PasskeyRequired {
			return nil, ErrPasskeyManagementProof
		}
	}
	handle, err := s.repo.GetUserHandle(ctx, userID)
	if err != nil {
		return nil, err
	}
	waUser, err := s.loadWebAuthnUser(ctx, user, handle)
	if err != nil {
		return nil, err
	}
	verificationErr := ErrPasskeyVerify
	if kind != passkeySessionRegistration {
		verificationErr = ErrPasskeyAssertion
	}
	if request == nil {
		return nil, verificationErr
	}
	credential, err := s.webAuthn.FinishRegistration(waUser, session.WebAuthn, request)
	if err != nil {
		return nil, verificationErr
	}

	record, err := s.repo.Create(ctx, &PasskeyCredentialRecord{
		UserID:                  userID,
		UserHandle:              handle,
		Name:                    normalizePasskeyName(name),
		Credential:              *credential,
		ExpectedPasskeyRequired: kind == passkeySessionVerifiedRegistration,
	})
	if err != nil {
		return nil, err
	}
	return passkeySummary(record), nil
}

func (s *PasskeyService) BeginLogin(
	ctx context.Context,
) (assertion *protocol.CredentialAssertion, sessionToken string, err error) {
	if err = s.requireEnabled(); err != nil {
		return nil, "", err
	}
	assertion, session, err := s.webAuthn.BeginDiscoverableLogin(
		webauthn.WithUserVerification(protocol.VerificationRequired),
	)
	if err != nil {
		return nil, "", fmt.Errorf("begin passkey login: %w", err)
	}
	sessionToken, err = s.sessions.Store(ctx, &PasskeySession{
		Kind:     passkeySessionLogin,
		WebAuthn: *session,
	}, passkeySessionTTL)
	if err != nil {
		return nil, "", err
	}
	return assertion, sessionToken, nil
}

func (s *PasskeyService) FinishLogin(
	ctx context.Context,
	sessionToken string,
	request *http.Request,
) (*User, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	session, err := s.sessions.Consume(ctx, sessionToken)
	if err != nil {
		return nil, err
	}
	if session == nil || session.Kind != passkeySessionLogin {
		return nil, ErrPasskeySession
	}

	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		record, lookupErr := s.repo.GetByCredentialID(ctx, rawID)
		if lookupErr != nil || record == nil || !bytes.Equal(record.UserHandle, userHandle) {
			return nil, ErrPasskeyVerify
		}
		account, lookupErr := s.userRepo.GetByID(ctx, record.UserID)
		if lookupErr != nil || account == nil || !account.IsActive() {
			return nil, ErrPasskeyVerify
		}
		return s.loadWebAuthnUser(ctx, account, record.UserHandle)
	}

	validatedUser, credential, err := s.webAuthn.FinishPasskeyLogin(handler, session.WebAuthn, request)
	if err != nil {
		return nil, ErrPasskeyVerify
	}
	waUser, ok := validatedUser.(*passkeyUser)
	if !ok || waUser.account == nil {
		return nil, ErrPasskeyVerify
	}
	if err = s.repo.UpdateCredential(ctx, waUser.account.ID, credential, time.Now().UTC()); err != nil {
		return nil, err
	}
	return waUser.account, nil
}

// BeginAssertion starts a verification ceremony for a known account and binds
// the challenge to the active browser session and the operation it authorizes.
func (s *PasskeyService) BeginAssertion(
	ctx context.Context, userID int64, browserSessionID, purpose string,
) (*protocol.CredentialAssertion, string, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(browserSessionID) == "" || !validPasskeyAssertionPurpose(purpose) {
		return nil, "", ErrPasskeySession
	}
	waUser, err := s.assertionUser(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	assertion, session, err := s.webAuthn.BeginLogin(waUser, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, "", fmt.Errorf("begin passkey assertion: %w", err)
	}
	token, err := s.sessions.Store(ctx, &PasskeySession{
		Kind:             purpose,
		UserID:           userID,
		BrowserSessionID: browserSessionID,
		WebAuthn:         *session,
	}, passkeySessionTTL)
	if err != nil {
		return nil, "", err
	}
	return assertion, token, nil
}

// FinishAssertion consumes the operation's challenge before checking any
// supplied proof. The ID returned is the credential actually verified for
// this account and can be used to atomically check for concurrent revocation.
func (s *PasskeyService) FinishAssertion(
	ctx context.Context, userID int64, browserSessionID, purpose, sessionToken string, request *http.Request,
) ([]byte, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(browserSessionID) == "" || !validPasskeyAssertionPurpose(purpose) {
		return nil, ErrPasskeySession
	}
	session, err := s.consumeBoundSession(ctx, userID, purpose, browserSessionID, sessionToken)
	if err != nil {
		return nil, err
	}
	if session.WebAuthn.UserVerification != protocol.VerificationRequired || request == nil {
		return nil, ErrPasskeyAssertion
	}
	waUser, err := s.assertionUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	credential, err := s.webAuthn.FinishLogin(waUser, session.WebAuthn, request)
	if err != nil {
		return nil, ErrPasskeyAssertion
	}
	if err := s.repo.UpdateCredential(ctx, userID, credential, time.Now().UTC()); err != nil {
		return nil, err
	}
	return append([]byte(nil), credential.ID...), nil
}

func validPasskeyAssertionPurpose(purpose string) bool {
	switch purpose {
	case PasskeyPurposeStepUp, PasskeyPurposeAuditClear, PasskeyPurposeTotpMigration:
		return true
	default:
		return false
	}
}

func (s *PasskeyService) consumeBoundSession(ctx context.Context, userID int64, kind, browserSessionID, token string) (*PasskeySession, error) {
	session, err := s.sessions.Consume(ctx, token)
	if err != nil {
		return nil, err
	}
	if session == nil || session.UserID != userID || session.Kind != kind || session.BrowserSessionID != browserSessionID {
		return nil, ErrPasskeySession
	}
	return session, nil
}

func (s *PasskeyService) activeUser(ctx context.Context, userID int64) (*User, error) {
	if userID <= 0 {
		return nil, ErrPasskeySession
	}
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil || user.ID != userID || !user.IsActive() {
		return nil, ErrUserNotActive
	}
	return user, nil
}

func (s *PasskeyService) assertionUser(ctx context.Context, userID int64) (*passkeyUser, error) {
	user, err := s.activeUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	handle, err := s.repo.GetUserHandle(ctx, userID)
	if errors.Is(err, ErrPasskeyNotFound) {
		return nil, ErrPasskeyRequired
	}
	if err != nil {
		return nil, err
	}
	waUser, err := s.loadWebAuthnUser(ctx, user, handle)
	if err != nil {
		return nil, err
	}
	if len(waUser.credentials) == 0 {
		return nil, ErrPasskeyRequired
	}
	return waUser, nil
}

func (s *PasskeyService) HasCredentials(ctx context.Context, userID int64) (bool, error) {
	if err := s.requireEnabled(); err != nil {
		return false, err
	}
	records, err := s.repo.ListByUserID(ctx, userID)
	return len(records) != 0, err
}

// MigrateTotp commits the account switch after the caller verifies the old
// TOTP and a passkey assertion. The repository rechecks the encrypted secret
// and verified credential in its transaction before retiring the old factor.
func (s *PasskeyService) MigrateTotp(ctx context.Context, userID int64, expectedEncryptedTOTP string, credentialID []byte) error {
	if err := s.requireEnabled(); err != nil {
		return err
	}
	if userID <= 0 || expectedEncryptedTOTP == "" || len(credentialID) == 0 {
		return ErrPasskeyAssertion
	}
	return s.repo.MigrateTotp(ctx, userID, expectedEncryptedTOTP, credentialID)
}

func (s *PasskeyService) List(ctx context.Context, userID int64) ([]PasskeyCredentialSummary, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	records, err := s.repo.ListByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	result := make([]PasskeyCredentialSummary, 0, len(records))
	for i := range records {
		result = append(result, *passkeySummary(&records[i]))
	}
	return result, nil
}

func (s *PasskeyService) Rename(ctx context.Context, userID, credentialID int64, name string) error {
	if err := s.requireEnabled(); err != nil {
		return err
	}
	return s.repo.Rename(ctx, userID, credentialID, normalizePasskeyName(name))
}

func (s *PasskeyService) Delete(ctx context.Context, userID, credentialID int64, password string) error {
	if err := s.requireEnabled(); err != nil {
		return err
	}
	user, err := s.activeUser(ctx, userID)
	if err != nil {
		return err
	}
	if user.PasskeyRequired {
		return ErrPasskeyManagementProof
	}
	if err = verifyPasskeyPassword(user, password); err != nil {
		return err
	}
	return s.repo.Delete(ctx, userID, credentialID, false)
}

// DeleteVerified revokes a credential on a migrated account after the caller
// checks a live passkey grant. The repository protects the last remaining key.
func (s *PasskeyService) DeleteVerified(ctx context.Context, userID, credentialID int64) error {
	if err := s.requireEnabled(); err != nil {
		return err
	}
	user, err := s.activeUser(ctx, userID)
	if err != nil {
		return err
	}
	if !user.PasskeyRequired {
		return ErrPasskeyManagementProof
	}
	return s.repo.Delete(ctx, userID, credentialID, true)
}

func (s *PasskeyService) loadWebAuthnUser(
	ctx context.Context,
	user *User,
	handle []byte,
) (*passkeyUser, error) {
	records, err := s.repo.ListByUserID(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	credentials := make([]webauthn.Credential, 0, len(records))
	for i := range records {
		credentials = append(credentials, records[i].Credential)
	}
	return &passkeyUser{account: user, handle: handle, credentials: credentials}, nil
}

func normalizePasskeyName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return defaultPasskeyName
	}
	runes := []rune(name)
	if len(runes) > maxPasskeyNameLength {
		name = string(runes[:maxPasskeyNameLength])
	}
	return name
}

func passkeySummary(record *PasskeyCredentialRecord) *PasskeyCredentialSummary {
	return &PasskeyCredentialSummary{
		ID:         record.ID,
		Name:       record.Name,
		CreatedAt:  record.CreatedAt,
		LastUsedAt: record.LastUsedAt,
		Backup:     record.Credential.Flags.BackupState,
	}
}

var _ webauthn.User = (*passkeyUser)(nil)
