package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
	"github.com/MarkoPoloResearchLab/loopaware/internal/storage"
	"github.com/MarkoPoloResearchLab/loopaware/internal/testutil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestServerRetainsOnlyCurrentAggregateCounts(testingT *testing.T) {
	var recoveryLog bytes.Buffer
	originalWriter := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = &recoveryLog
	testingT.Cleanup(func() { gin.DefaultErrorWriter = originalWriter })
	sqlite := testutil.NewSQLiteTestDatabase(testingT)
	database, err := storage.OpenDatabase(sqlite.Configuration())
	require.NoError(testingT, err)
	require.NoError(testingT, storage.AutoMigrate(database))
	site := model.Site{ID: storage.NewID(), Name: "Game", AllowedOrigin: "https://game.example", TrafficProfile: model.TrafficProfileAggregate}
	require.NoError(testingT, database.Create(&site).Error)
	rows := []model.SiteVisitCount{
		{SiteID: site.ID, Date: time.Now().UTC().AddDate(0, 0, -180).Format("2006-01-02"), Count: 12},
		{SiteID: site.ID, Date: time.Now().UTC().Format("2006-01-02"), Count: 3},
	}
	require.NoError(testingT, database.Create(&rows).Error)
	listener := startPinguinServer(testingT)
	application := NewServerApplication().WithDatabaseOpener(func(storage.Config) (*gorm.DB, error) { return database, nil })
	application.WithServerRunner(func(server *http.Server) error {
		httpServer := httptest.NewServer(server.Handler)
		defer httpServer.Close()
		collect := func(status int) {
			testingT.Helper()
			request, err := http.NewRequest(http.MethodPost, httpServer.URL+"/public/sites/"+site.ID+"/visit-counts", strings.NewReader("{}"))
			require.NoError(testingT, err)
			request.Header.Set("Origin", site.AllowedOrigin)
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("User-Agent", "private-device-marker")
			response, err := httpServer.Client().Do(request)
			require.NoError(testingT, err)
			response.Body.Close()
			require.Equal(testingT, status, response.StatusCode)
		}
		assertCount := func(count int64) {
			testingT.Helper()
			var remaining []model.SiteVisitCount
			require.NoError(testingT, database.Find(&remaining).Error)
			require.Equal(testingT, []model.SiteVisitCount{{SiteID: site.ID, Date: rows[1].Date, Count: count}}, remaining)
		}
		collect(http.StatusNoContent)
		assertCount(4)
		// Panic after the upsert, while the request transaction still owns the write.
		var injected atomic.Bool
		require.NoError(testingT, database.Callback().Create().After("gorm:create").Register("panic_count", func(tx *gorm.DB) {
			if _, ok := tx.Statement.Dest.(*model.SiteVisitCount); ok && tx.Error == nil && tx.RowsAffected == 1 && injected.CompareAndSwap(false, true) {
				panic("private-transport-marker")
			}
		}))
		defer database.Callback().Create().Remove("panic_count")
		collect(http.StatusInternalServerError)
		require.True(testingT, injected.Load())
		require.NotContains(testingT, recoveryLog.String(), "private-")
		assertCount(4)
		collect(http.StatusNoContent)
		assertCount(5)
		return http.ErrServerClosed
	})
	command, err := application.Command()
	require.NoError(testingT, err)
	require.NoError(testingT, command.Flags().Set(flagNameConfigFile, writeServerConfig(testingT, validServerConfigYAML(listener.Addr().String()))))
	require.NoError(testingT, command.Execute())
}
