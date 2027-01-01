package api_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarkoPoloResearchLab/loopaware/internal/api"
	"github.com/MarkoPoloResearchLab/loopaware/internal/storage"
	"github.com/MarkoPoloResearchLab/loopaware/internal/testutil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"
)

func healthReadinessRouter(database *gorm.DB, logger *zap.Logger, sender api.EmailSender) (*gin.Engine, func()) {
	handlers := api.NewPublicHandlers(database, logger, nil, nil, nil, nil, false, "http://localhost", "health-test", nil, api.VisitCollectionPolicy{})
	alerts, stopAlerts := api.NewStorageAlerts(logger, sender, []string{"admin@example.org"})
	router := gin.New()
	router.Use(api.RequestLogger(logger), alerts)
	router.GET(api.HealthPath, handlers.Health)
	return router, stopAlerts
}

func TestHealthReadinessAndQuietSuccess(testingT *testing.T) {
	fixture := testutil.NewSQLiteTestDatabase(testingT)
	database, err := storage.OpenDatabase(fixture.Configuration())
	require.NoError(testingT, err)
	require.NoError(testingT, storage.AutoMigrate(database))
	core, logs := observer.New(zap.InfoLevel)
	sender := &recordingEmailSender{testingT: testingT}
	router, stopAlerts := healthReadinessRouter(database, zap.New(core), sender)
	defer stopAlerts()
	server := httptest.NewServer(router)
	defer server.Close()
	check := func(status int, body string) {
		response, requestErr := server.Client().Get(server.URL + api.HealthPath)
		require.NoError(testingT, requestErr)
		defer response.Body.Close()
		payload, readErr := io.ReadAll(response.Body)
		require.NoError(testingT, readErr)
		require.Equal(testingT, status, response.StatusCode)
		require.Equal(testingT, "no-store", response.Header.Get("Cache-Control"))
		require.JSONEq(testingT, body, string(payload))
	}
	check(http.StatusOK, `{"status":"ok"}`)
	require.Zero(testingT, logs.Len())
	require.Zero(testingT, sender.CallCount())
	connection, err := database.DB()
	require.NoError(testingT, err)
	require.NoError(testingT, connection.Close())
	check(http.StatusServiceUnavailable, `{"status":"unavailable"}`)
	require.Equal(testingT, 1, logs.FilterMessage("health_probe_failed").Len())
	require.Equal(testingT, 1, logs.FilterMessage("http").Len())
	check(http.StatusServiceUnavailable, `{"status":"unavailable"}`)
	stopAlerts()
	require.Equal(testingT, 1, sender.CallCount())
	alert := sender.LastCall()
	require.Equal(testingT, "admin@example.org", alert.Recipient)
	require.Contains(testingT, alert.Message, "health check")
	require.NotContains(testingT, alert.Message, "database is closed")
	require.Empty(testingT, logs.FilterMessage("health_probe_failed").All()[0].ContextMap())
}

func TestHealthReadinessDetectsExclusiveFileLock(testingT *testing.T) {
	config := storage.Config{DriverName: storage.DriverNameSQLite, DataSourceName: "file:" + filepath.Join(testingT.TempDir(), "health.sqlite")}
	database, err := storage.OpenDatabase(config)
	require.NoError(testingT, err)
	connection, err := database.DB()
	require.NoError(testingT, err)
	defer connection.Close()
	require.NoError(testingT, storage.AutoMigrate(database))
	config.DataSourceName += "?_txlock=exclusive"
	blocker, err := storage.OpenDatabase(config)
	require.NoError(testingT, err)
	blockingPool, err := blocker.DB()
	require.NoError(testingT, err)
	defer blockingPool.Close()

	sender := &recordingEmailSender{testingT: testingT}
	router, stopAlerts := healthReadinessRouter(database, zap.NewNop(), sender)
	defer stopAlerts()
	server := httptest.NewServer(router)
	defer server.Close()
	check := func(expected int) {
		testingT.Helper()
		response, err := server.Client().Get(server.URL + api.HealthPath)
		require.NoError(testingT, err)
		defer response.Body.Close()
		require.Equal(testingT, expected, response.StatusCode)
	}
	check(http.StatusOK)
	require.NoError(testingT, blocker.Transaction(func(_ *gorm.DB) error {
		// The driver's connection ping succeeds even when it cannot read a table.
		require.NoError(testingT, connection.PingContext(testingT.Context()))
		check(http.StatusServiceUnavailable)
		return nil
	}))
	check(http.StatusOK)
	stopAlerts()
	require.Equal(testingT, 1, sender.CallCount())
}

func TestHealthReadinessOccupiedPoolAndCallerCancellation(testingT *testing.T) {
	synctest.Test(testingT, func(testingT *testing.T) {
		fixture := testutil.NewSQLiteTestDatabase(testingT)
		database, err := storage.OpenDatabase(fixture.Configuration())
		require.NoError(testingT, err)
		pool, err := database.DB()
		require.NoError(testingT, err)
		defer pool.Close()
		require.NoError(testingT, storage.AutoMigrate(database))
		sender := &recordingEmailSender{testingT: testingT}
		router, stopAlerts := healthReadinessRouter(database, zap.NewNop(), sender)
		defer stopAlerts()
		probe := func(caller context.Context, expected int) {
			testingT.Helper()
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequestWithContext(caller, http.MethodGet, api.HealthPath, nil))
			require.Equal(testingT, expected, response.Code)
			synctest.Wait()
		}
		var probeDeadline time.Time
		require.NoError(testingT, database.Callback().Query().Before("gorm:query").Register("capture_probe_deadline", func(query *gorm.DB) {
			probeDeadline, _ = query.Statement.Context.Deadline()
		}))
		require.NoError(testingT, database.Transaction(func(_ *gorm.DB) error {
			canceled, cancel := context.WithCancel(testingT.Context())
			cancel()
			probe(canceled, http.StatusServiceUnavailable)
			require.Zero(testingT, sender.CallCount())

			expectedDeadline := time.Now().Add(time.Second)
			probe(testingT.Context(), http.StatusServiceUnavailable)
			require.Equal(testingT, expectedDeadline, probeDeadline)
			require.Equal(testingT, 1, sender.CallCount())
			return nil
		}))
		probe(testingT.Context(), http.StatusOK)
	})
}
