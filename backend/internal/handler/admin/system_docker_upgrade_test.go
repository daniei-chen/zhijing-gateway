//go:build unit

package admin

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/daniei-chen/zhijing-gateway/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSystemDockerUpgradeHostProtocol(t *testing.T) {
	gin.SetMode(gin.TestMode)
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	require.NoError(t, err)
	var requested atomic.Int32
	agent := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"job":null}`))
			return
		}
		var payload map[string]any
		assertPayload := json.NewDecoder(r.Body).Decode(&payload) == nil && len(payload) == 1 && payload["version"] == "0.2.27"
		if r.Method != http.MethodPost || !assertPayload {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if requested.Add(1) > 1 {
			w.WriteHeader(http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"job":{"id":"job1","version":"0.2.27","state":"running"}}`))
	})}
	t.Cleanup(func() { _ = agent.Close() })
	go func() { _ = agent.Serve(listener) }()

	h := NewSystemHandler(nil, nil)
	router := gin.New()
	router.POST("/system/docker-upgrade", h.StartDockerUpgrade)
	router.GET("/system/docker-upgrade", h.DockerUpgradeStatus)
	request := func(method, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(method, "/system/docker-upgrade", strings.NewReader(body)))
		return rec
	}

	require.Equal(t, http.StatusServiceUnavailable, request(http.MethodGet, "").Code)
	h.SetDockerUpgrade(service.NewDockerUpgradeClient(socket))
	status := request(http.MethodGet, "")
	require.Equal(t, http.StatusOK, status.Code)
	require.Equal(t, "no-store", status.Header().Get("Cache-Control"))
	require.Contains(t, status.Body.String(), `"job":null`)
	for _, invalid := range []string{
		`{"version":"0.2.27","image":"ghcr.io/other/gateway"}`,
		`{"version":"0.2.27-rc.1"}`,
		`{"version":"0.2.27"} {"version":"0.2.28"}`,
		`{"version":"` + strings.Repeat("9", 1024) + `"}`,
	} {
		require.Equal(t, http.StatusBadRequest, request(http.MethodPost, invalid).Code)
	}
	require.Zero(t, requested.Load())

	accepted := request(http.MethodPost, `{"version":"0.2.27"}`)
	require.Equal(t, http.StatusAccepted, accepted.Code)
	require.Contains(t, accepted.Body.String(), `"state":"running"`)
	busy := request(http.MethodPost, `{"version":"0.2.27"}`)
	require.Equal(t, http.StatusConflict, busy.Code)
	require.Contains(t, busy.Body.String(), `"reason":"DOCKER_UPGRADE_BUSY"`)
}
