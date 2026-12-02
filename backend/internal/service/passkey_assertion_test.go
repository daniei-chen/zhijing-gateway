package service

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/stretchr/testify/require"
)

type passkeyAssertionRepo struct {
	PasskeyRepository
	handle     []byte
	records    []PasskeyCredentialRecord
	credential *webauthn.Credential
}

func (r *passkeyAssertionRepo) GetUserHandle(context.Context, int64) ([]byte, error) {
	if len(r.handle) == 0 {
		return nil, ErrPasskeyNotFound
	}
	return r.handle, nil
}

func (r *passkeyAssertionRepo) EnsureUserHandle(context.Context, int64, []byte) ([]byte, error) {
	return r.handle, nil
}

func (r *passkeyAssertionRepo) ListByUserID(context.Context, int64) ([]PasskeyCredentialRecord, error) {
	return r.records, nil
}

func (r *passkeyAssertionRepo) UpdateCredential(_ context.Context, _ int64, credential *webauthn.Credential, _ time.Time) error {
	r.credential = credential
	return nil
}

type passkeyAssertionStore struct {
	session *PasskeySession
	ttl     time.Duration
}

func (s *passkeyAssertionStore) Store(_ context.Context, session *PasskeySession, ttl time.Duration) (string, error) {
	s.session = session
	s.ttl = ttl
	return "assertion-token", nil
}

func (s *passkeyAssertionStore) Consume(_ context.Context, token string) (*PasskeySession, error) {
	if token != "assertion-token" || s.session == nil {
		return nil, ErrPasskeySession
	}
	session := s.session
	s.session = nil
	return session, nil
}

func TestPasskeyAssertionBindsAccountBrowserAndPurpose(t *testing.T) {
	ctx := context.Background()
	user := &User{ID: 7, Email: "user@example.com", Status: StatusActive}
	svc, _ := newPasskeyPwService(t, user)
	repo := &passkeyAssertionRepo{handle: []byte("passkey-test-user-handle")}
	store := &passkeyAssertionStore{}
	svc.repo, svc.sessions = repo, store

	_, _, err := svc.BeginAssertion(ctx, user.ID, "browser-a", PasskeyPurposeStepUp)
	require.ErrorIs(t, err, ErrPasskeyRequired)
	repo.records = []PasskeyCredentialRecord{{Credential: webauthn.Credential{ID: []byte("credential-id")}}}
	_, _, err = svc.BeginAssertion(ctx, user.ID, "", PasskeyPurposeStepUp)
	require.ErrorIs(t, err, ErrPasskeySession)
	_, _, err = svc.BeginAssertion(ctx, user.ID, "browser-a", passkeySessionLogin)
	require.ErrorIs(t, err, ErrPasskeySession)

	for _, tc := range []struct {
		name    string
		userID  int64
		browser string
		purpose string
	}{
		{"account", user.ID + 1, "browser-a", PasskeyPurposeStepUp},
		{"browser", user.ID, "browser-b", PasskeyPurposeStepUp},
		{"purpose", user.ID, "browser-a", PasskeyPurposeAuditClear},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertion, token, err := svc.BeginAssertion(ctx, user.ID, "browser-a", PasskeyPurposeStepUp)
			require.NoError(t, err)
			require.Equal(t, protocol.VerificationRequired, assertion.Response.UserVerification)
			require.Equal(t, passkeySessionTTL, store.ttl)
			_, err = svc.FinishAssertion(ctx, tc.userID, tc.browser, tc.purpose, token, nil)
			require.ErrorIs(t, err, ErrPasskeySession)
			_, err = svc.FinishAssertion(ctx, user.ID, "browser-a", PasskeyPurposeStepUp, token, nil)
			require.ErrorIs(t, err, ErrPasskeySession)
			require.Nil(t, repo.credential)
		})
	}
}

func TestPasskeyAssertionVerifiesUserAndUpdatesCredential(t *testing.T) {
	ctx := context.Background()
	user := &User{ID: 7, Email: "user@example.com", Status: StatusActive}
	svc, _ := newPasskeyPwService(t, user)
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	publicKey, err := webauthncbor.Marshal(webauthncose.EC2PublicKeyData{
		PublicKeyData: webauthncose.PublicKeyData{
			KeyType: int64(webauthncose.EllipticKey), Algorithm: int64(webauthncose.AlgES256),
		},
		Curve:  int64(webauthncose.P256),
		XCoord: privateKey.X.FillBytes(make([]byte, 32)),
		YCoord: privateKey.Y.FillBytes(make([]byte, 32)),
	})
	require.NoError(t, err)
	credentialID := []byte("credential-id")
	repo := &passkeyAssertionRepo{
		handle: []byte("passkey-test-user-handle"),
		records: []PasskeyCredentialRecord{{Credential: webauthn.Credential{
			ID: credentialID, PublicKey: publicKey,
		}}},
	}
	svc.repo, svc.sessions = repo, &passkeyAssertionStore{}

	assertion, token, err := svc.BeginAssertion(ctx, user.ID, "browser-a", PasskeyPurposeAuditClear)
	require.NoError(t, err)
	challenge := base64.RawURLEncoding.EncodeToString(assertion.Response.Challenge)
	request := signedPasskeyAssertion(t, privateKey, credentialID, challenge, protocol.FlagUserPresent)
	_, err = svc.FinishAssertion(ctx, user.ID, "browser-a", PasskeyPurposeAuditClear, token, request)
	require.ErrorIs(t, err, ErrPasskeyAssertion)
	require.Nil(t, repo.credential)

	assertion, token, err = svc.BeginAssertion(ctx, user.ID, "browser-a", PasskeyPurposeAuditClear)
	require.NoError(t, err)
	challenge = base64.RawURLEncoding.EncodeToString(assertion.Response.Challenge)
	request = signedPasskeyAssertion(t, privateKey, credentialID, challenge, protocol.FlagUserPresent|protocol.FlagUserVerified)
	id, err := svc.FinishAssertion(ctx, user.ID, "browser-a", PasskeyPurposeAuditClear, token, request)
	require.NoError(t, err)
	require.Equal(t, credentialID, id)
	require.NotNil(t, repo.credential)
	require.Equal(t, uint32(1), repo.credential.Authenticator.SignCount)
	_, err = svc.FinishAssertion(ctx, user.ID, "browser-a", PasskeyPurposeAuditClear, token, request)
	require.ErrorIs(t, err, ErrPasskeySession)
}

func signedPasskeyAssertion(t *testing.T, privateKey *ecdsa.PrivateKey, id []byte, challenge string, flags protocol.AuthenticatorFlags) *http.Request {
	t.Helper()
	encode := base64.RawURLEncoding.EncodeToString
	clientData, err := json.Marshal(map[string]string{
		"type": "webauthn.get", "challenge": challenge, "origin": "https://sub2api.example.com",
	})
	require.NoError(t, err)
	rpHash := sha256.Sum256([]byte("sub2api.example.com"))
	authData := make([]byte, 37)
	copy(authData, rpHash[:])
	authData[32] = byte(flags)
	binary.BigEndian.PutUint32(authData[33:], 1)
	clientHash := sha256.Sum256(clientData)
	signedData := sha256.Sum256(append(authData, clientHash[:]...))
	signature, err := ecdsa.SignASN1(rand.Reader, privateKey, signedData[:])
	require.NoError(t, err)
	body, err := json.Marshal(map[string]any{
		"type": "public-key", "id": encode(id), "rawId": encode(id),
		"response": map[string]string{
			"authenticatorData": encode(authData), "clientDataJSON": encode(clientData), "signature": encode(signature),
		},
	})
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	return request
}

func TestPasskeyMigrationRegistrationBindsLegacyAccountAndBrowser(t *testing.T) {
	ctx := context.Background()
	user := &User{ID: 7, Email: "user@example.com", Status: StatusActive}
	svc, _ := newPasskeyPwService(t, user)
	store := &passkeyAssertionStore{}
	svc.repo = &passkeyAssertionRepo{handle: []byte("passkey-test-user-handle")}
	svc.sessions = store

	_, _, err := svc.BeginTotpMigrationRegistration(ctx, user.ID, "browser-a")
	require.ErrorIs(t, err, ErrTotpNotSetup)
	secret := "encrypted-test-secret"
	user.TotpEnabled, user.TotpSecretEncrypted = true, &secret
	_, token, err := svc.BeginTotpMigrationRegistration(ctx, user.ID, "browser-a")
	require.NoError(t, err)
	_, err = svc.FinishRegistration(ctx, user.ID, token, "", nil)
	require.ErrorIs(t, err, ErrPasskeySession)
	_, token, err = svc.BeginTotpMigrationRegistration(ctx, user.ID, "browser-a")
	require.NoError(t, err)
	_, err = svc.FinishTotpMigrationRegistration(ctx, user.ID, "browser-b", token, "", nil)
	require.ErrorIs(t, err, ErrPasskeySession)
	_, token, err = svc.BeginTotpMigrationRegistration(ctx, user.ID, "browser-a")
	require.NoError(t, err)
	user.TotpEnabled = false
	_, err = svc.FinishTotpMigrationRegistration(ctx, user.ID, "browser-a", token, "", nil)
	require.ErrorIs(t, err, ErrTotpNotSetup)
}

func TestMigratedPasskeyManagementRejectsPasswordOnly(t *testing.T) {
	ctx := context.Background()
	user := &User{ID: 7, Email: "user@example.com", Status: StatusActive}
	require.NoError(t, user.SetPassword("correct-password"))
	svc, repo := newPasskeyPwService(t, user)
	svc.sessions = &passkeyAssertionStore{}

	_, token, err := svc.BeginRegistration(ctx, user.ID, "correct-password")
	require.NoError(t, err)
	user.PasskeyRequired = true
	_, err = svc.FinishRegistration(ctx, user.ID, token, "", nil)
	require.ErrorIs(t, err, ErrPasskeyManagementProof)
	_, _, err = svc.BeginRegistration(ctx, user.ID, "correct-password")
	require.ErrorIs(t, err, ErrPasskeyManagementProof)
	require.ErrorIs(t, svc.Delete(ctx, user.ID, 1, "correct-password"), ErrPasskeyManagementProof)
	require.False(t, repo.deleteCalled)

	_, token, err = svc.BeginVerifiedRegistration(ctx, user.ID, "browser-a")
	require.NoError(t, err)
	_, err = svc.FinishVerifiedRegistration(ctx, user.ID, "browser-b", token, "", nil)
	require.ErrorIs(t, err, ErrPasskeySession)
	require.NoError(t, svc.DeleteVerified(ctx, user.ID, 1))
	require.True(t, repo.deleteCalled)
}
