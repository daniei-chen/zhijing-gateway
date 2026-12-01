package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/daniei-chen/zhijing-gateway/internal/config"
	"github.com/daniei-chen/zhijing-gateway/internal/server/middleware"
	"github.com/daniei-chen/zhijing-gateway/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type auditClearProofStore struct {
	session *service.PasskeySession
}

func (s *auditClearProofStore) Store(context.Context, *service.PasskeySession, time.Duration) (string, error) {
	panic("unexpected challenge creation")
}

func (s *auditClearProofStore) Consume(context.Context, string) (*service.PasskeySession, error) {
	session := s.session
	s.session = nil
	return session, nil
}

func TestAuditLogClearDoesNotAcceptLegacyOrReusableProofsDuringRetirement(t *testing.T) {
	for _, test := range []struct {
		name      string
		body      string
		sessionID string
		wantCode  string
		status    int
	}{
		{"legacy TOTP alone", `{"totp_code":"123456"}`, "browser", "PASSKEY_ASSERTION_REQUIRED", http.StatusBadRequest},
		{"valid session required", `{"session_token":"proof","credential":{}}`, "", "STEP_UP_SESSION_REQUIRED", http.StatusForbidden},
		{"step-up proof has different purpose", `{"session_token":"proof","credential":{}}`, "browser", "PASSKEY_SESSION_INVALID", http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := &auditClearProofStore{session: &service.PasskeySession{
				Kind:             service.PasskeyPurposeStepUp,
				UserID:           7,
				BrowserSessionID: "browser",
			}}
			passkeys, err := service.NewPasskeyService(&config.Config{WebAuthn: config.WebAuthnConfig{
				Enabled:       true,
				RPID:          "example.com",
				RPDisplayName: "Test",
				RPOrigins:     []string{"https://example.com"},
			}}, nil, store, nil)
			require.NoError(t, err)
			totp := service.NewTotpService(nil, nil, nil, nil, nil, nil)
			totp.ConfigurePasskeyStepUp(passkeys, true)

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/audit-logs/clear", strings.NewReader(test.body))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
			c.Set(middleware.ContextKeySessionID, test.sessionID)
			c.Set("auth_method", service.AuditAuthMethodJWT)

			// A nil audit service also makes an accidental transition to deletion fail.
			NewAuditLogHandler(nil, totp).Clear(c)
			require.Equal(t, test.status, recorder.Code)
			require.Contains(t, recorder.Body.String(), test.wantCode)
		})
	}
}
