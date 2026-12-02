package handler

import (
	"net/http"

	"github.com/daniei-chen/zhijing-gateway/internal/pkg/response"
	"github.com/daniei-chen/zhijing-gateway/internal/server/middleware"
	"github.com/daniei-chen/zhijing-gateway/internal/service"
	"github.com/gin-gonic/gin"
)

// ProvidePasskeyHandler wires passkey assertions to session verification.
func ProvidePasskeyHandler(passkeys *service.PasskeyService, auth *service.AuthService, settings *service.SettingService, stepUp *service.StepUpService) *PasskeyHandler {
	h := NewPasskeyHandler(passkeys, auth, settings)
	h.stepUpService = stepUp
	return h
}

func interactiveBrowserSession(c *gin.Context) (int64, string, bool) {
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

func (h *PasskeyHandler) BeginAssertion(c *gin.Context) {
	if !h.requirePasskeysEnabled(c) {
		return
	}
	userID, sessionID, ok := interactiveBrowserSession(c)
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
	if !h.requirePasskeysEnabled(c) {
		return
	}
	userID, sessionID, ok := interactiveBrowserSession(c)
	if !ok {
		return
	}
	req, ok := bindPasskeyFinishRequest(c)
	if !ok {
		return
	}
	ttl, err := h.stepUpService.VerifyPasskeyStepUp(c.Request.Context(), userID, sessionID, req.SessionToken, cloneRequestWithJSON(c.Request, req.Credential))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, stepUpResponse{Verified: true, ExpiresIn: int64(ttl.Seconds())})
}

func (h *PasskeyHandler) requirePasskeyManagementProof(c *gin.Context) (string, bool) {
	userID, sessionID, ok := interactiveBrowserSession(c)
	if !ok {
		return "", false
	}
	granted, err := h.stepUpService.HasPasskeyStepUpGrant(c.Request.Context(), userID, sessionID)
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

func (h *PasskeyHandler) passkeyRequired(c *gin.Context, userID int64) (bool, bool) {
	required, err := h.passkeys.RequiresPasskey(c.Request.Context(), userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return false, false
	}
	return required, true
}
