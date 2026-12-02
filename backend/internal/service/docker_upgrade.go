package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	infraerrors "github.com/daniei-chen/zhijing-gateway/internal/pkg/errors"
	"golang.org/x/mod/semver"
)

const dockerReleaseAsset = "docker-release.json"

var (
	ErrDockerUpgradeUnavailable = infraerrors.ServiceUnavailable("DOCKER_UPGRADE_UNAVAILABLE", "Docker release agent is unavailable")
	ErrDockerUpgradeBusy        = infraerrors.Conflict("DOCKER_UPGRADE_BUSY", "A Docker upgrade is running or requires operator review")
	ErrDockerUpgradeVersion     = infraerrors.BadRequest("DOCKER_UPGRADE_VERSION_INVALID", "A stable Zhijing version is required")
)

type DockerUpgradeJob struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	State   string `json:"state"`
}

type DockerUpgradeStatus struct {
	Job *DockerUpgradeJob `json:"job"`
}

// DockerUpgradeClient can ask the host agent to install a version and read its
// status. The address, methods and payload are independent of request headers.
type DockerUpgradeClient struct {
	client *http.Client
}

func NewDockerUpgradeClient(socketPath string) *DockerUpgradeClient {
	dialer := &net.Dialer{}
	return &DockerUpgradeClient{client: &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", socketPath)
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

func validDockerVersion(version string) bool {
	tag := "v" + version
	return len(version) <= 32 && strings.Count(version, ".") == 2 &&
		semver.Canonical(tag) == tag && semver.Prerelease(tag) == ""
}

func hasDockerReleaseAsset(assets []Asset) bool {
	for _, asset := range assets {
		if asset.Name == dockerReleaseAsset {
			return true
		}
	}
	return false
}

func (c *DockerUpgradeClient) Status(ctx context.Context) (*DockerUpgradeStatus, error) {
	return c.request(ctx, http.MethodGet, nil, http.StatusOK)
}

func (c *DockerUpgradeClient) Start(ctx context.Context, version string) (*DockerUpgradeJob, error) {
	if !validDockerVersion(version) {
		return nil, ErrDockerUpgradeVersion
	}
	body, _ := json.Marshal(map[string]string{"version": version})
	status, err := c.request(ctx, http.MethodPost, body, http.StatusAccepted)
	if err != nil {
		return nil, err
	}
	if status.Job == nil || status.Job.Version != version {
		return nil, ErrDockerUpgradeUnavailable
	}
	return status.Job, nil
}

func (c *DockerUpgradeClient) request(ctx context.Context, method string, body []byte, expectedStatus int) (*DockerUpgradeStatus, error) {
	if c == nil {
		return nil, ErrDockerUpgradeUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://zhijing-upgrade/", bytes.NewReader(body))
	if err != nil {
		return nil, ErrDockerUpgradeUnavailable
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.client.Do(req)
	if err != nil {
		return nil, ErrDockerUpgradeUnavailable
	}
	defer func() { _ = res.Body.Close() }()

	if res.StatusCode == http.StatusConflict && method == http.MethodPost {
		return nil, ErrDockerUpgradeBusy
	}
	if res.StatusCode != expectedStatus {
		return nil, ErrDockerUpgradeUnavailable
	}
	var status DockerUpgradeStatus
	if err := json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&status); err != nil {
		return nil, ErrDockerUpgradeUnavailable
	}
	return &status, nil
}
