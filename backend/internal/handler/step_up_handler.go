package handler

import (
	"net/http"

	"github.com/daniei-chen/zhijing-gateway/internal/pkg/response"
	"github.com/daniei-chen/zhijing-gateway/internal/service"
	"github.com/gin-gonic/gin"
)

type StepUpHandler struct {
	service *service.StepUpService
}

func NewStepUpHandler(verification *service.StepUpService) *StepUpHandler {
	return &StepUpHandler{service: verification}
}

type stepUpResponse struct {
	Verified  bool  `json:"verified"`
	ExpiresIn int64 `json:"expires_in"`
}

func (h *StepUpHandler) VerifyPassword(c *gin.Context) {
	userID, sessionID, ok := interactiveBrowserSession(c)
	if !ok {
		return
	}
	var req struct {
		Password string `json:"password" binding:"required"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorFrom(c, service.ErrPasswordRequired)
		return
	}
	ttl, err := h.service.VerifyPasswordStepUp(c.Request.Context(), userID, sessionID, req.Password)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, stepUpResponse{Verified: true, ExpiresIn: int64(ttl.Seconds())})
}
