package api_test

import (
	"encoding/json"
	"image/gif"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/MarkoPoloResearchLab/loopaware/internal/api"
	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
	"github.com/MarkoPoloResearchLab/loopaware/internal/storage"
)

func TestTrafficIdentityConcurrentCollectionAndReports(testingT *testing.T) {
	database, err := storage.OpenDatabase(storage.Config{
		DriverName:     storage.DriverNameSQLite,
		DataSourceName: "file:" + filepath.Join(testingT.TempDir(), "traffic.sqlite") + "?_foreign_keys=on",
	})
	require.NoError(testingT, err)
	pool, err := database.DB()
	require.NoError(testingT, err)
	testingT.Cleanup(func() { require.NoError(testingT, pool.Close()) })
	require.NoError(testingT, storage.AutoMigrate(database))
	site := insertSite(testingT, database, "Traffic under load", testVisitOrigin, testUserEmailAddress)

	// The same visitor on opposite sides of UTC midnight counts once overall and once on each day.
	midnight := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -2)
	sharedVisitor := storage.NewID()
	for _, occurred := range []time.Time{midnight.Add(-time.Second), midnight} {
		visit, err := model.NewSiteVisit(model.SiteVisitInput{
			SiteID: site.ID, URL: testVisitOriginPage, VisitorID: sharedVisitor, Occurred: occurred,
		})
		require.NoError(testingT, err)
		require.NoError(testingT, database.Create(&visit).Error)
	}

	collector := api.NewPublicHandlers(database, zap.NewNop(), nil, nil, nil, nil, false, testVisitOrigin, "traffic-storage-test", nil, api.VisitCollectionPolicy{})
	reports := api.NewSiteHandlers(database, zap.NewNop(), testWidgetBaseURL, nil, nil, nil)
	router := gin.New()
	router.GET(testVisitPath, collector.CollectVisit)
	router.Use(func(context *gin.Context) {
		context.Set(testSessionContextKey, &api.CurrentUser{Email: testUserEmailAddress, Role: api.RoleUser})
	})
	const reportRoute = "/api/sites/:id/visits/"
	router.GET(reportRoute+"stats", reports.VisitStats)
	router.GET(reportRoute+"trend", reports.VisitTrend)
	server := httptest.NewServer(router)
	defer server.Close()
	reportURL := server.URL + "/api/sites/" + site.ID + "/visits/"
	statsURL := reportURL + "stats?interval=7days"
	pixelURL := server.URL + testVisitQueryPrefix + site.ID + "&url=" + url.QueryEscape(testVisitOriginPage) + "&visitor_id="
	const visitCount = 32
	start := make(chan struct{})
	var requests sync.WaitGroup
	for range visitCount {
		request, err := http.NewRequestWithContext(testingT.Context(), http.MethodGet, pixelURL+storage.NewID(), nil)
		require.NoError(testingT, err)
		request.Header.Set("Origin", testVisitOrigin)
		request.Header.Set("User-Agent", "Mozilla/5.0 Chrome/143.0")
		requests.Go(func() {
			<-start
			response, err := server.Client().Do(request)
			if !assert.NoError(testingT, err) {
				return
			}
			defer response.Body.Close()
			if assert.Equal(testingT, http.StatusOK, response.StatusCode) {
				assert.Equal(testingT, "image/gif", response.Header.Get("Content-Type"))
				_, err = gif.Decode(response.Body)
				assert.NoError(testingT, err)
			}
		})
		requests.Go(func() {
			<-start
			response, err := server.Client().Get(statsURL)
			if !assert.NoError(testingT, err) {
				return
			}
			defer response.Body.Close()
			if assert.Equal(testingT, http.StatusOK, response.StatusCode) {
				var stats api.VisitStatsResponse
				assert.NoError(testingT, json.NewDecoder(response.Body).Decode(&stats))
				assert.Equal(testingT, site.ID, stats.SiteID)
				assert.GreaterOrEqual(testingT, stats.VisitCount, int64(2))
				assert.LessOrEqual(testingT, stats.VisitCount, int64(visitCount+2))
			}
		})
	}
	close(start)
	requests.Wait()

	fetchReport := func(endpoint string, payload any) {
		testingT.Helper()
		response, err := server.Client().Get(endpoint)
		require.NoError(testingT, err)
		defer response.Body.Close()
		require.Equal(testingT, http.StatusOK, response.StatusCode)
		require.NoError(testingT, json.NewDecoder(response.Body).Decode(payload))
	}
	var stats api.VisitStatsResponse
	fetchReport(statsURL, &stats)
	require.EqualValues(testingT, visitCount+2, stats.VisitCount)
	require.EqualValues(testingT, visitCount+1, stats.UniqueVisitorCount)
	var trend api.VisitTrendResponse
	fetchReport(reportURL+"trend?interval=7days", &trend)
	require.Equal(testingT, site.ID, trend.SiteID)
	require.Len(testingT, trend.Trend, 7)
	var total int64
	for _, point := range trend.Trend {
		total += point.PageViews
		require.Equal(testingT, point.PageViews, point.UniqueVisitors)
	}
	require.Equal(testingT, stats.VisitCount, total)
	for _, date := range []time.Time{midnight.AddDate(0, 0, -1), midnight} {
		require.Contains(testingT, trend.Trend, api.VisitTrendPoint{Date: date.Format(time.DateOnly), PageViews: 1, UniqueVisitors: 1})
	}
}
