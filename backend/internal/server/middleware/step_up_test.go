package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/daniei-chen/zhijing-gateway/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubStepUpGrantChecker struct {
	granted bool
	err     error
}

func (s stubStepUpGrantChecker) HasStepUpGrant(ctx context.Context, userID int64, sessionKey string) (bool, error) {
	return s.granted, s.err
}

type stubStepUpUserReader struct {
	user *service.User
	err  error
}

func (s stubStepUpUserReader) GetByID(ctx context.Context, id int64) (*service.User, error) {
	return s.user, s.err
}

type stubStepUpSettingReader struct {
	enabled bool
}

func (s stubStepUpSettingReader) IsStepUpEnabled(ctx context.Context) bool {
	return s.enabled
}

// stepUpEnabled 功能开关开启的设置桩，供既有门控分支测试使用。
var stepUpEnabled = stubStepUpSettingReader{enabled: true}

func newStepUpTestContext(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/sensitive", nil)
	return c, rec
}

func TestEnforceStepUpRejectsAdminAPIKey(t *testing.T) {
	c, rec := newStepUpTestContext(t)
	c.Set("auth_method", service.AuditAuthMethodAdminAPIKey)

	ok := enforceStepUp(c, stubStepUpGrantChecker{granted: true}, stubStepUpUserReader{user: &service.User{TotpEnabled: true}}, stepUpEnabled)

	require.False(t, ok)
	require.True(t, c.IsAborted())
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Contains(t, rec.Body.String(), "STEP_UP_ADMIN_API_KEY_FORBIDDEN")
}

func TestEnforceStepUpRejectsMachineCredentialsEvenWithUserGrant(t *testing.T) {
	for method, reason := range map[string]string{
		service.AuditAuthMethodMCPOAuth: "STEP_UP_MCP_OAUTH_FORBIDDEN",
		// Unknown credential types are denied by default, not silently allowed.
		"future_machine_token": "STEP_UP_MACHINE_CREDENTIAL_FORBIDDEN",
	} {
		c, rec := newStepUpTestContext(t)
		c.Set("auth_method", method)
		c.Set(string(ContextKeyUser), AuthSubject{UserID: 1})
		ok := enforceStepUp(c, stubStepUpGrantChecker{granted: true}, stubStepUpUserReader{user: &service.User{TotpEnabled: true}}, stepUpEnabled)
		require.False(t, ok, method)
		require.Equal(t, http.StatusForbidden, rec.Code, method)
		require.Contains(t, rec.Body.String(), reason, method)
	}
}

func TestMachineCredentialReasonAllowlistsBrowserSessions(t *testing.T) {
	for method, want := range map[string]bool{
		"": false, service.AuditAuthMethodJWT: false,
		service.AuditAuthMethodAdminAPIKey: true, service.AuditAuthMethodMCPOAuth: true, "unknown": true,
	} {
		c, _ := newStepUpTestContext(t)
		c.Set("auth_method", method)
		_, machine := MachineCredentialReason(c)
		require.Equal(t, want, machine, method)
	}
}

func TestEnforceStepUpRequiresAuthSubject(t *testing.T) {
	c, rec := newStepUpTestContext(t)

	ok := enforceStepUp(c, stubStepUpGrantChecker{granted: true}, stubStepUpUserReader{user: &service.User{TotpEnabled: true}}, stepUpEnabled)

	require.False(t, ok)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestEnforceStepUpRequiresTotpEnabled(t *testing.T) {
	c, rec := newStepUpTestContext(t)
	c.Set(string(ContextKeyUser), AuthSubject{UserID: 1})

	ok := enforceStepUp(c, stubStepUpGrantChecker{granted: true}, stubStepUpUserReader{user: &service.User{ID: 1, TotpEnabled: false}}, stepUpEnabled)

	require.False(t, ok)
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Contains(t, rec.Body.String(), "STEP_UP_TOTP_NOT_ENABLED")
}

func TestEnforceStepUpFailsClosedOnGrantError(t *testing.T) {
	c, rec := newStepUpTestContext(t)
	c.Set(string(ContextKeyUser), AuthSubject{UserID: 1})

	ok := enforceStepUp(c, stubStepUpGrantChecker{err: errors.New("redis down")}, stubStepUpUserReader{user: &service.User{ID: 1, TotpEnabled: true}}, stepUpEnabled)

	require.False(t, ok)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	require.Contains(t, rec.Body.String(), "STEP_UP_UNAVAILABLE")
}

func TestEnforceStepUpRequiresGrant(t *testing.T) {
	c, rec := newStepUpTestContext(t)
	c.Set(string(ContextKeyUser), AuthSubject{UserID: 1})

	ok := enforceStepUp(c, stubStepUpGrantChecker{granted: false}, stubStepUpUserReader{user: &service.User{ID: 1, TotpEnabled: true}}, stepUpEnabled)

	require.False(t, ok)
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Contains(t, rec.Body.String(), "STEP_UP_REQUIRED")
}

func TestEnforceStepUpPassesWithGrant(t *testing.T) {
	c, _ := newStepUpTestContext(t)
	c.Set(string(ContextKeyUser), AuthSubject{UserID: 1})

	ok := enforceStepUp(c, stubStepUpGrantChecker{granted: true}, stubStepUpUserReader{user: &service.User{ID: 1, TotpEnabled: true}}, stepUpEnabled)

	require.True(t, ok)
	require.False(t, c.IsAborted())
}

type passkeyStepUpTestChecker struct {
	stepUpGrantChecker
	enrolled bool
	grantErr error
	grants   map[int64]map[string]bool
}

func (s passkeyStepUpTestChecker) PasskeyStepUpEnabled() bool { return true }

func (s passkeyStepUpTestChecker) HasPasskeyStepUpCredentials(context.Context, int64) (bool, error) {
	return s.enrolled, nil
}

func (s passkeyStepUpTestChecker) HasPasskeyStepUpGrant(_ context.Context, userID int64, sessionID string) (bool, error) {
	return s.grants[userID][sessionID], s.grantErr
}

func TestForcedStepUpUsesPasskeyGrantsForCurrentSessionDuringRetirement(t *testing.T) {
	for _, test := range []struct {
		name     string
		method   string
		userID   int64
		session  string
		enrolled bool
		grantErr error
		wantCode string
		status   int
	}{
		{name: "current session verified", method: "jwt", userID: 1, session: "verified-browser", enrolled: true, status: http.StatusOK},
		{name: "different session", method: "jwt", userID: 1, session: "different-browser", enrolled: true, wantCode: "STEP_UP_REQUIRED", status: http.StatusForbidden},
		{name: "different account", method: "jwt", userID: 2, session: "verified-browser", enrolled: true, wantCode: "STEP_UP_REQUIRED", status: http.StatusForbidden},
		{name: "legacy session", method: "jwt", userID: 1, enrolled: true, wantCode: "STEP_UP_SESSION_REQUIRED", status: http.StatusForbidden},
		{name: "no passkey", method: "jwt", userID: 1, session: "verified-browser", wantCode: "STEP_UP_PASSKEY_NOT_ENROLLED", status: http.StatusForbidden},
		{name: "redis failure", method: "jwt", userID: 1, session: "verified-browser", enrolled: true, grantErr: errors.New("redis unavailable"), wantCode: "STEP_UP_UNAVAILABLE", status: http.StatusServiceUnavailable},
		{name: "machine credential", method: service.AuditAuthMethodAdminAPIKey, userID: 1, session: "verified-browser", enrolled: true, wantCode: "STEP_UP_ADMIN_API_KEY_FORBIDDEN", status: http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, rec := newStepUpTestContext(t)
			c.Set("auth_method", test.method)
			c.Set(string(ContextKeyUser), AuthSubject{UserID: test.userID})
			c.Set(ContextKeySessionID, test.session)
			checker := passkeyStepUpTestChecker{
				stepUpGrantChecker: stubStepUpGrantChecker{granted: true},
				enrolled:           test.enrolled,
				grantErr:           test.grantErr,
				grants:             map[int64]map[string]bool{1: {"verified-browser": true}},
			}
			forcedStepUpAuth(checker, nil)(c)
			require.Equal(t, test.status, rec.Code)
			require.Equal(t, test.wantCode != "", c.IsAborted())
			require.Equal(t, test.wantCode, forcedStepUpAuditExtra(t, c)[auditExtraForcedStepUpReason])
		})
	}
}

// 功能开关关闭时：不论 TOTP/grant/凭证类型，一律放行（恢复门控引入前行为）。
func TestEnforceStepUpDisabledSkipsAllChecks(t *testing.T) {
	disabled := stubStepUpSettingReader{enabled: false}

	t.Run("no totp, no grant", func(t *testing.T) {
		c, _ := newStepUpTestContext(t)
		c.Set(string(ContextKeyUser), AuthSubject{UserID: 1})

		ok := enforceStepUp(c, stubStepUpGrantChecker{granted: false}, stubStepUpUserReader{user: &service.User{ID: 1, TotpEnabled: false}}, disabled)

		require.True(t, ok)
		require.False(t, c.IsAborted())
	})

	t.Run("admin api key", func(t *testing.T) {
		c, _ := newStepUpTestContext(t)
		c.Set("auth_method", service.AuditAuthMethodAdminAPIKey)

		ok := enforceStepUp(c, stubStepUpGrantChecker{granted: false}, stubStepUpUserReader{user: nil, err: errors.New("should not be called")}, disabled)

		require.True(t, ok)
		require.False(t, c.IsAborted())
	})
}

// settings 为 nil 时保持门控（fail-closed），避免装配缺陷静默关闭安全控制。
func TestEnforceStepUpNilSettingsFailsClosed(t *testing.T) {
	c, rec := newStepUpTestContext(t)
	c.Set(string(ContextKeyUser), AuthSubject{UserID: 1})

	ok := enforceStepUp(c, stubStepUpGrantChecker{granted: false}, stubStepUpUserReader{user: &service.User{ID: 1, TotpEnabled: true}}, nil)

	require.False(t, ok)
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Contains(t, rec.Body.String(), "STEP_UP_REQUIRED")
}

// EnforceStepUp 收到 nil *service.SettingService 时不得因 typed-nil 装箱绕过门控：
// 未认证请求仍应被拦截（401），而不是当作"开关关闭"放行。
func TestEnforceStepUpTypedNilSettingServiceFailsClosed(t *testing.T) {
	require.Nil(t, stepUpSettingsOrNil(nil))

	c, rec := newStepUpTestContext(t)

	ok := EnforceStepUp(c, nil, nil, nil)

	require.False(t, ok)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

// forcedStepUpAuditExtra 取出强制门写入的审计字段。
func forcedStepUpAuditExtra(t *testing.T, c *gin.Context) map[string]any {
	t.Helper()
	value, ok := c.Get(auditCtxKeyExtra)
	require.True(t, ok, "强制门必须写审计字段")
	extra, ok := value.(map[string]any)
	require.True(t, ok)
	return extra
}

// TestForcedStepUpAuthDoesNotReadGlobalSwitch 是 DAN-48 的中间件级断言：
// 同一个 settings（IsStepUpEnabled=false）下，软门放行、强制门拒绝。
func TestForcedStepUpAuthDoesNotReadGlobalSwitch(t *testing.T) {
	disabled := stubStepUpSettingReader{enabled: false}
	grantChecker := stubStepUpGrantChecker{granted: false}
	userReader := stubStepUpUserReader{user: &service.User{ID: 1, TotpEnabled: true}}

	softContext, _ := newStepUpTestContext(t)
	softContext.Set(string(ContextKeyUser), AuthSubject{UserID: 1})
	stepUpAuth(grantChecker, userReader, disabled)(softContext)
	require.False(t, softContext.IsAborted(), "全局开关关闭时软门应放行（对照组）")

	forcedContext, rec := newStepUpTestContext(t)
	forcedContext.Set(string(ContextKeyUser), AuthSubject{UserID: 1})
	forcedStepUpAuth(grantChecker, userReader)(forcedContext)

	require.True(t, forcedContext.IsAborted())
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Contains(t, rec.Body.String(), "STEP_UP_REQUIRED")
	extra := forcedStepUpAuditExtra(t, forcedContext)
	require.Equal(t, auditForcedStepUpDenied, extra[auditExtraForcedStepUpResult])
	require.Equal(t, "STEP_UP_REQUIRED", extra[auditExtraForcedStepUpReason])
}

func TestForcedStepUpAuthPassesVerifiedSession(t *testing.T) {
	c, _ := newStepUpTestContext(t)
	c.Set(string(ContextKeyUser), AuthSubject{UserID: 1})

	forcedStepUpAuth(
		stubStepUpGrantChecker{granted: true},
		stubStepUpUserReader{user: &service.User{ID: 1, TotpEnabled: true}},
	)(c)

	require.False(t, c.IsAborted())
	extra := forcedStepUpAuditExtra(t, c)
	require.Equal(t, auditForcedStepUpAllowed, extra[auditExtraForcedStepUpResult])
	require.Equal(t, "", extra[auditExtraForcedStepUpReason])
}

func TestForcedStepUpAuthRejectsMachineCredentials(t *testing.T) {
	c, rec := newStepUpTestContext(t)
	c.Set("auth_method", service.AuditAuthMethodAdminAPIKey)
	c.Set(string(ContextKeyUser), AuthSubject{UserID: 1})

	forcedStepUpAuth(
		stubStepUpGrantChecker{granted: true},
		stubStepUpUserReader{user: &service.User{ID: 1, TotpEnabled: true}},
	)(c)

	require.True(t, c.IsAborted())
	require.Contains(t, rec.Body.String(), "STEP_UP_ADMIN_API_KEY_FORBIDDEN")
	extra := forcedStepUpAuditExtra(t, c)
	require.Equal(t, "STEP_UP_ADMIN_API_KEY_FORBIDDEN", extra[auditExtraForcedStepUpReason])
}
