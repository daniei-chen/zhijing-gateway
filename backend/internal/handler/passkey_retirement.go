package handler

import (
	"net/http"

	"github.com/daniei-chen/zhijing-gateway/internal/pkg/response"
	"github.com/daniei-chen/zhijing-gateway/internal/server/middleware"
	"github.com/daniei-chen/zhijing-gateway/internal/service"
	"github.com/gin-gonic/gin"
)

// ProvidePasskeyHandler wires the existing legacy authenticator into the
// migration endpoints while enrolled accounts still have an old factor.
func ProvidePasskeyHandler(passkeys *service.PasskeyService, auth *service.AuthService, settings *service.SettingService, totp *service.TotpService) *PasskeyHandler {
	h := NewPasskeyHandler(passkeys, auth, settings)
	h.totpService = totp
	return h
}

func passkeyBrowserSession(c *gin.Context) (int64, string, bool) {
	if reason, machine := middleware.MachineCredentialReason(c); machine {
		response.ErrorWithDetails(c, http.StatusForbidden, "A browser session is required", reason, nil)
		return 0, "", false
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	sessionID := c.GetString(middleware.ContextKeySessionID)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "Sign in to continue")
		return 0, "", false
	}
	if sessionID == "" {
		response.ErrorWithDetails(c, http.StatusForbidden, "Sign in again to continue with a browser session", "STEP_UP_SESSION_REQUIRED", nil)
		return 0, "", false
	}
	return subject.UserID, sessionID, true
}

func (h *PasskeyHandler) requireTotpRetirement(c *gin.Context) bool {
	if h.totpService == nil || !h.settingSvc.TotpRetirementEnabled() {
		response.ErrorFrom(c, service.ErrPasskeysDisabled)
		return false
	}
	return true
}

func (h *PasskeyHandler) BeginAssertion(c *gin.Context) {
	if !h.requireTotpRetirement(c) {
		return
	}
	userID, sessionID, ok := passkeyBrowserSession(c)
	if !ok {
		return
	}
	var req struct {
		Purpose string `json:"purpose" binding:"required"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "A passkey assertion purpose is required")
		return
	}
	if req.Purpose == service.PasskeyPurposeAuditClear {
		role, _ := middleware.GetUserRoleFromContext(c)
		if role != service.RoleAdmin {
			response.Forbidden(c, "An admin session is required")
			return
		}
	}
	assertion, token, err := h.passkeys.BeginAssertion(c.Request.Context(), userID, sessionID, req.Purpose)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, passkeyOptionsResponse{SessionToken: token, Options: assertion})
}

func (h *PasskeyHandler) FinishStepUp(c *gin.Context) {
	if !h.requireTotpRetirement(c) {
		return
	}
	userID, sessionID, ok := passkeyBrowserSession(c)
	if !ok {
		return
	}
	req, ok := bindPasskeyFinishRequest(c)
	if !ok {
		return
	}
	ttl, err := h.totpService.VerifyPasskeyStepUp(c.Request.Context(), userID, sessionID, req.SessionToken, cloneRequestWithJSON(c.Request, req.Credential))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, TotpStepUpResponse{Verified: true, ExpiresIn: int64(ttl.Seconds())})
}

func (h *PasskeyHandler) BeginMigrationRegistration(c *gin.Context) {
	if !h.requireTotpRetirement(c) {
		return
	}
	userID, sessionID, ok := passkeyBrowserSession(c)
	if !ok {
		return
	}
	var req struct {
		TotpCode string `json:"totp_code" binding:"required,len=6"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "A six-digit verification code is required")
		return
	}
	ctx := c.Request.Context()
	if _, err := h.totpService.VerifyMigrationCode(ctx, userID, req.TotpCode); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	creation, token, err := h.passkeys.BeginTotpMigrationRegistration(ctx, userID, sessionID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, passkeyOptionsResponse{SessionToken: token, Options: creation})
}

func (h *PasskeyHandler) FinishMigrationRegistration(c *gin.Context) {
	if !h.requireTotpRetirement(c) {
		return
	}
	userID, sessionID, ok := passkeyBrowserSession(c)
	if !ok {
		return
	}
	req, ok := bindPasskeyFinishRequest(c)
	if !ok {
		return
	}
	credential, err := h.passkeys.FinishTotpMigrationRegistration(c.Request.Context(), userID, sessionID, req.SessionToken, req.Name, cloneRequestWithJSON(c.Request, req.Credential))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, credential)
}

func (h *PasskeyHandler) FinishMigration(c *gin.Context) {
	if !h.requireTotpRetirement(c) {
		return
	}
	userID, sessionID, ok := passkeyBrowserSession(c)
	if !ok {
		return
	}
	req, ok := bindPasskeyFinishRequest(c)
	if !ok {
		return
	}
	if len(req.TotpCode) != 6 {
		response.BadRequest(c, "A six-digit verification code is required")
		return
	}
	ctx := c.Request.Context()
	previous, err := h.totpService.VerifyMigrationCode(ctx, userID, req.TotpCode)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	credentialID, err := h.passkeys.FinishAssertion(ctx, userID, sessionID, service.PasskeyPurposeTotpMigration, req.SessionToken, cloneRequestWithJSON(c.Request, req.Credential))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if err = h.passkeys.MigrateTotp(ctx, userID, previous, credentialID); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"success": true})
}

func (h *PasskeyHandler) passkeyLifecycleStatus(c *gin.Context, userID int64) (*service.TotpStatus, bool) {
	if h.totpService == nil {
		return &service.TotpStatus{}, true
	}
	status, err := h.totpService.GetStatus(c.Request.Context(), userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return nil, false
	}
	return status, true
}

func (h *PasskeyHandler) requirePasskeyManagementProof(c *gin.Context) (string, bool) {
	userID, sessionID, ok := passkeyBrowserSession(c)
	if !ok {
		return "", false
	}
	granted, err := h.totpService.HasPasskeyStepUpGrant(c.Request.Context(), userID, sessionID)
	if err != nil {
		response.ErrorWithDetails(c, http.StatusServiceUnavailable, "Step-up verification service unavailable", "STEP_UP_UNAVAILABLE", nil)
		return "", false
	}
	if !granted {
		response.ErrorWithDetails(c, http.StatusForbidden, "Verify your passkey before changing your sign-in credentials", "PASSKEY_STEP_UP_REQUIRED", nil)
		return "", false
	}
	return sessionID, true
}
