package admin

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/daniei-chen/zhijing-gateway/internal/pkg/response"
	"github.com/daniei-chen/zhijing-gateway/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

func (h *SystemHandler) DockerUpgradeStatus(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	status, err := h.dockerUpgrade.Status(c.Request.Context())
	if response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, status)
}

func (h *SystemHandler) StartDockerUpgrade(c *gin.Context) {
	var request struct {
		Version string `json:"version"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || decoder.Decode(new(any)) != io.EOF {
		response.Error(c, http.StatusBadRequest, "Invalid Docker upgrade request")
		return
	}

	job, err := h.dockerUpgrade.Start(c.Request.Context(), request.Version)
	if response.ErrorFrom(c, err) {
		return
	}
	middleware.SetAuditExtra(c, map[string]any{
		"docker_upgrade_job": job.ID, "docker_upgrade_version": job.Version,
	})
	response.Accepted(c, job)
}
