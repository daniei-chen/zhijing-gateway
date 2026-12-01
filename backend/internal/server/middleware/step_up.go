package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/daniei-chen/zhijing-gateway/internal/service"

	"github.com/gin-gonic/gin"
)

// StepUpAuthMiddleware 敏感操作 step-up 2FA 门控中间件类型（读取 settings.step_up_enabled）。
type StepUpAuthMiddleware gin.HandlerFunc

// ForcedStepUpAuthMiddleware 不读 settings.step_up_enabled 的强制 step-up 门控类型。
// 单独定义类型是为了让 wire 能按类型区分两套门（同类型两个 provider 会让 injector 无法生成）。
type ForcedStepUpAuthMiddleware gin.HandlerFunc

// 强制门写进管理面审计的两个字段（见 SetAuditExtra 的白名单）。
const (
	auditExtraForcedStepUpResult = "forced_step_up_result"
	auditExtraForcedStepUpReason = "forced_step_up_reason"

	auditForcedStepUpAllowed = "allowed"
	auditForcedStepUpDenied  = "denied"
)

// stepUpGrantChecker 抽象 TOTP step-up 授权检查能力（由 TotpService 实现）。
type stepUpGrantChecker interface {
	HasStepUpGrant(ctx context.Context, userID int64, sessionKey string) (bool, error)
}

type passkeyStepUpChecker interface {
	PasskeyStepUpEnabled() bool
	HasPasskeyStepUpCredentials(ctx context.Context, userID int64) (bool, error)
	HasPasskeyStepUpGrant(ctx context.Context, userID int64, sessionID string) (bool, error)
}

// stepUpUserReader 抽象用户读取能力（检查 TOTP 是否启用）。
type stepUpUserReader interface {
	GetByID(ctx context.Context, id int64) (*service.User, error)
}

// stepUpSettingReader 抽象 step-up 功能开关读取能力（由 SettingService 实现）。
type stepUpSettingReader interface {
	IsStepUpEnabled(ctx context.Context) bool
}

// StepUpSessionKey 计算 step-up 授权的会话键：
// 优先绑定当前会话（refresh token family），无会话 ID 的旧 token 退化为用户级键。
func StepUpSessionKey(c *gin.Context, userID int64) string {
	if sid := c.GetString(ContextKeySessionID); sid != "" {
		return sid
	}
	return fmt.Sprintf("u%d", userID)
}

// PasskeyStepUpSessionID uses the authenticated refresh-token family ID.
// Unlike legacy TOTP, it never falls back to a user-wide grant key.
func PasskeyStepUpSessionID(c *gin.Context) string {
	id := c.GetString(ContextKeySessionID)
	if strings.TrimSpace(id) == "" {
		return ""
	}
	return id
}

// NewStepUpAuthMiddleware verifies the configured second factor on sensitive
// operations when settings.step_up_enabled is set.
func NewStepUpAuthMiddleware(
	totpService *service.TotpService,
	userService *service.UserService,
	settingService *service.SettingService,
) StepUpAuthMiddleware {
	return StepUpAuthMiddleware(stepUpAuth(stepUpGrantOrNil(totpService), stepUpUserOrNil(userService), stepUpSettingsOrNil(settingService)))
}

// NewForcedStepUpAuthMiddleware always verifies the configured second factor.
// Use it for endpoints that expose credentials, elevate privileges, move funds
// or make irreversible changes.
func NewForcedStepUpAuthMiddleware(
	totpService *service.TotpService,
	userService *service.UserService,
) ForcedStepUpAuthMiddleware {
	return ForcedStepUpAuthMiddleware(forcedStepUpAuth(stepUpGrantOrNil(totpService), stepUpUserOrNil(userService)))
}

// forcedStepUpAuth 与 stepUpAuth 共用判定，只把 settings 固定为 nil（fail-closed）。
func forcedStepUpAuth(grantChecker stepUpGrantChecker, userReader stepUpUserReader) gin.HandlerFunc {
	return func(c *gin.Context) {
		granted, reason := enforceStepUpWithReason(c, grantChecker, userReader, nil)
		result := auditForcedStepUpAllowed
		if !granted {
			result = auditForcedStepUpDenied
		}
		// 审计中间件在链路返回后读取这些字段：拒绝原因（机器凭证/未配置验证方式/无授权窗口）
		// 是事后区分「脚本用错凭证」和「会话被劫持」的唯一线索。
		SetAuditExtra(c, map[string]any{
			auditExtraForcedStepUpResult: result,
			auditExtraForcedStepUpReason: reason,
		})
		if !granted {
			slog.WarnContext(c.Request.Context(), "forced step-up denied",
				"method", c.Request.Method,
				"path", c.FullPath(),
				"reason", reason,
			)
			return
		}
		c.Next()
	}
}

// stepUpSettingsOrNil 将可能为 nil 的具体指针归一化为接口，
// 避免 typed-nil 装箱后绕过 enforceStepUp 内的 nil 判断。
func stepUpSettingsOrNil(settingService *service.SettingService) stepUpSettingReader {
	if settingService == nil {
		return nil
	}
	return settingService
}

func stepUpAuth(grantChecker stepUpGrantChecker, userReader stepUpUserReader, settings stepUpSettingReader) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !enforceStepUp(c, grantChecker, userReader, settings) {
			return
		}
		c.Next()
	}
}

// EnforceStepUp 对当前请求执行与 StepUpAuthMiddleware 相同语义的 step-up 门控，
// 供 handler 在需要按请求内容条件触发时调用（如仅当把用户角色提升为管理员时）。
// 校验失败时写入错误响应并中止请求，返回 false；通过返回 true。
func EnforceStepUp(
	c *gin.Context,
	totpService *service.TotpService,
	userService *service.UserService,
	settingService *service.SettingService,
) bool {
	return enforceStepUp(c, stepUpGrantOrNil(totpService), stepUpUserOrNil(userService), stepUpSettingsOrNil(settingService))
}

// EnforceStepUpAlways 与 EnforceStepUp 语义相同但不读取功能开关，无条件执行门控。
// 供调用方已确知门控必须生效的场景使用（如"关闭 step-up 开关"本身：调用方刚从
// 持久化设置读到开关为开启状态，不应依赖二次读取——读取失败会导致门控被跳过）。
func EnforceStepUpAlways(
	c *gin.Context,
	totpService *service.TotpService,
	userService *service.UserService,
) bool {
	return enforceStepUp(c, stepUpGrantOrNil(totpService), stepUpUserOrNil(userService), nil)
}

// MachineCredentialReason allowlists interactive browser sessions: the user
// router leaves auth_method empty and the admin router sets "jwt". Every other
// method (admin API keys, MCP OAuth, future credential types) is a machine
// credential and is denied by default; the reason distinguishes known kinds.
func MachineCredentialReason(c *gin.Context) (string, bool) {
	switch c.GetString("auth_method") {
	case "", service.AuditAuthMethodJWT:
		return "", false
	case service.AuditAuthMethodAdminAPIKey:
		return "STEP_UP_ADMIN_API_KEY_FORBIDDEN", true
	case service.AuditAuthMethodMCPOAuth:
		return "STEP_UP_MCP_OAUTH_FORBIDDEN", true
	default:
		return "STEP_UP_MACHINE_CREDENTIAL_FORBIDDEN", true
	}
}

func enforceStepUp(c *gin.Context, grantChecker stepUpGrantChecker, userReader stepUpUserReader, settings stepUpSettingReader) bool {
	granted, _ := enforceStepUpWithReason(c, grantChecker, userReader, settings)
	return granted
}

// enforceStepUpWithReason 的判定与 enforceStepUp 完全一致，额外返回拒绝原因码
// （通过时为空串），供需要在审计里记录 step-up 状态的调用方使用。
func enforceStepUpWithReason(c *gin.Context, grantChecker stepUpGrantChecker, userReader stepUpUserReader, settings stepUpSettingReader) (bool, string) {
	// 功能开关关闭时直接放行（含 admin API key），恢复门控引入前的行为。
	// settings 为 nil 时保持门控（fail-closed）：正常装配不会出现 nil。
	if settings != nil && !settings.IsStepUpEnabled(c.Request.Context()) {
		return true, ""
	}

	if reason, machine := MachineCredentialReason(c); machine {
		AbortWithError(c, 403, reason,
			"Machine credentials cannot access this endpoint; a two-factor verified browser session is required")
		return false, reason
	}

	subject, ok := GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		AbortWithError(c, 401, "UNAUTHORIZED", "Authorization required")
		return false, "UNAUTHORIZED"
	}
	if passkeys, ok := grantChecker.(passkeyStepUpChecker); ok && passkeys.PasskeyStepUpEnabled() {
		return enforcePasskeyStepUp(c, passkeys, subject.UserID)
	}
	if grantChecker == nil || userReader == nil {
		AbortWithError(c, http.StatusServiceUnavailable, "STEP_UP_UNAVAILABLE", "Step-up verification service unavailable")
		return false, "STEP_UP_UNAVAILABLE"
	}

	user, err := userReader.GetByID(c.Request.Context(), subject.UserID)
	if err != nil || user == nil {
		AbortWithError(c, 500, "INTERNAL_ERROR", "Failed to load user")
		return false, "INTERNAL_ERROR"
	}
	if !user.TotpEnabled {
		AbortWithError(c, 403, "STEP_UP_TOTP_NOT_ENABLED",
			"This operation requires two-factor authentication; please enable TOTP first")
		return false, "STEP_UP_TOTP_NOT_ENABLED"
	}

	sessionKey := StepUpSessionKey(c, subject.UserID)
	granted, err := grantChecker.HasStepUpGrant(c.Request.Context(), subject.UserID, sessionKey)
	if err != nil {
		// 安全门控故障时选择 fail-closed。
		AbortWithError(c, 503, "STEP_UP_UNAVAILABLE", "Step-up verification service unavailable")
		return false, "STEP_UP_UNAVAILABLE"
	}
	if !granted {
		AbortWithError(c, 403, "STEP_UP_REQUIRED",
			"This operation requires recent two-factor verification")
		return false, "STEP_UP_REQUIRED"
	}

	return true, ""
}

func enforcePasskeyStepUp(c *gin.Context, checker passkeyStepUpChecker, userID int64) (bool, string) {
	sessionID := PasskeyStepUpSessionID(c)
	if sessionID == "" {
		AbortWithError(c, http.StatusForbidden, "STEP_UP_SESSION_REQUIRED", "Sign in again to verify this operation with a passkey")
		return false, "STEP_UP_SESSION_REQUIRED"
	}
	ctx := c.Request.Context()
	enrolled, err := checker.HasPasskeyStepUpCredentials(ctx, userID)
	if err != nil {
		AbortWithError(c, http.StatusServiceUnavailable, "STEP_UP_UNAVAILABLE", "Step-up verification service unavailable")
		return false, "STEP_UP_UNAVAILABLE"
	}
	if !enrolled {
		AbortWithError(c, http.StatusForbidden, "STEP_UP_PASSKEY_NOT_ENROLLED", "Add a passkey to your account before verifying this operation")
		return false, "STEP_UP_PASSKEY_NOT_ENROLLED"
	}
	granted, err := checker.HasPasskeyStepUpGrant(ctx, userID, sessionID)
	if err != nil {
		AbortWithError(c, http.StatusServiceUnavailable, "STEP_UP_UNAVAILABLE", "Step-up verification service unavailable")
		return false, "STEP_UP_UNAVAILABLE"
	}
	if !granted {
		AbortWithError(c, http.StatusForbidden, "STEP_UP_REQUIRED", "This operation requires recent passkey verification")
		return false, "STEP_UP_REQUIRED"
	}
	return true, ""
}
