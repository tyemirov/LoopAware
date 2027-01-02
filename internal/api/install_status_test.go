package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/MarkoPoloResearchLab/loopaware/internal/api"
	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
)

const (
	installSiteOrigin    = "https://myblog.example"
	installBlockedOrigin = "https://www.myblog.example"
	installOwnerEmail    = "owner@example.com"
	installEmailHeader   = "X-Test-Email"
	installErrorsPath    = "/public/errors"
)

type installStatus struct {
	Collectors []struct {
		Collector        string `json:"collector"`
		LastAcceptedAt   int64  `json:"last_accepted_at"`
		LastAcceptedDate string `json:"last_accepted_date"`
		Origin           string `json:"origin"`
	} `json:"collectors"`
	BlockedOrigins []struct {
		Origin         string   `json:"origin"`
		Collectors     []string `json:"collectors"`
		LastRejectedAt int64    `json:"last_rejected_at"`
	} `json:"blocked_origins"`
}

type installHarness struct {
	apiHarness
	testingT *testing.T
	site     model.Site
}

func newInstallHarness(testingT *testing.T) installHarness {
	testingT.Helper()
	harness := installHarness{apiHarness: buildAPIHarness(testingT, nil, nil, nil), testingT: testingT}
	harness.site = insertSite(testingT, harness.database, "My Blog", installSiteOrigin, installOwnerEmail)
	siteHandlers := api.NewSiteHandlers(harness.database, zap.NewNop(), testWidgetBaseURL, nil, nil, nil)
	sentryHandlers := api.NewSentryHandlers(harness.database, zap.NewNop(), nil, testWidgetBaseURL)
	harness.router.POST(installErrorsPath, sentryHandlers.CaptureBrowserError)
	managed := harness.router.Group("/api", func(context *gin.Context) {
		require.NoError(testingT, api.SetCurrentUser(context, &api.CurrentUser{Email: context.GetHeader(installEmailHeader), Role: api.RoleUser}))
	})
	managed.GET("/sites/:id/install-status", siteHandlers.InstallStatus)
	managed.PATCH("/sites/:id", siteHandlers.UpdateSite)
	managed.DELETE("/sites/:id", siteHandlers.DeleteSite)
	return harness
}

func (harness installHarness) send(method string, path string, body any, origin string, expectedStatus int) {
	harness.testingT.Helper()
	recorder := performJSONRequest(harness.testingT, harness.router, method, path, body, map[string]string{"Origin": origin})
	require.Equal(harness.testingT, expectedStatus, recorder.Code, recorder.Body.String())
}

func (harness installHarness) reject(origin string, clientIP string) {
	harness.testingT.Helper()
	request := httptest.NewRequest(http.MethodGet, "/public/widget-config?site_id="+harness.site.ID, nil)
	request.Header.Set("Origin", origin)
	request.RemoteAddr = clientIP + ":1234"
	recorder := httptest.NewRecorder()
	harness.router.ServeHTTP(recorder, request)
	require.Equal(harness.testingT, http.StatusForbidden, recorder.Code, recorder.Body.String())
}

func (harness installHarness) manage(method string, path string, body any, expectedStatus int) []byte {
	harness.testingT.Helper()
	recorder := performJSONRequest(harness.testingT, harness.router, method, "/api/sites/"+harness.site.ID+path, body, map[string]string{installEmailHeader: installOwnerEmail})
	require.Equal(harness.testingT, expectedStatus, recorder.Code, recorder.Body.String())
	return recorder.Body.Bytes()
}

func (harness installHarness) status() installStatus {
	harness.testingT.Helper()
	var status installStatus
	require.NoError(harness.testingT, json.Unmarshal(harness.manage(http.MethodGet, "/install-status", nil, http.StatusOK), &status))
	return status
}

func (harness installHarness) feedbackBody(sourceURL string) map[string]any {
	return map[string]any{"site_id": harness.site.ID, "contact": "visitor@example.com", "message": "Hello", "source_url": sourceURL}
}

func (harness installHarness) errorBody(pageURL string) map[string]any {
	return map[string]any{
		"site_id": harness.site.ID, "event_id": fmt.Sprintf("event-%d", time.Now().UnixNano()), "timestamp": time.Now().UTC().Format(time.RFC3339),
		"platform": "javascript", "environment": "production", "level": "error", "message": "Broken", "exception_type": "Error",
		"stacktrace": []map[string]any{{"filename": "app.js", "function": "run", "line": 1, "column": 1, "in_app": true}},
		"request":    map[string]any{"url": pageURL},
	}
}

func TestInstallStatusReportsTheLastAcceptedEventOfEachCollector(testingT *testing.T) {
	harness := newInstallHarness(testingT)
	waiting := harness.status()
	require.Len(testingT, waiting.Collectors, 4)
	for _, collector := range waiting.Collectors {
		require.Zero(testingT, collector.LastAcceptedAt, collector.Collector)
		require.Empty(testingT, collector.Origin, collector.Collector)
	}
	require.Empty(testingT, waiting.BlockedOrigins)

	// The dashboard test page saves feedback with no page address.
	require.NoError(testingT, harness.database.Create(&model.Feedback{ID: "dashboard-test", SiteID: harness.site.ID, Contact: "test", Message: "test"}).Error)
	require.Zero(testingT, harness.status().Collectors[0].LastAcceptedAt)

	page := installSiteOrigin + "/post?private=1"
	startedAt := time.Now().Unix()
	harness.send(http.MethodPost, "/public/feedback", harness.feedbackBody(page), installSiteOrigin, http.StatusOK)
	harness.send(http.MethodPost, "/public/subscriptions", map[string]any{"site_id": harness.site.ID, "email": "reader@example.com", "source_url": page}, installSiteOrigin, http.StatusOK)
	harness.send(http.MethodGet, "/public/visits?site_id="+harness.site.ID+"&url="+installSiteOrigin+"/post", nil, installSiteOrigin, http.StatusOK)
	harness.send(http.MethodPost, installErrorsPath, harness.errorBody(page), installSiteOrigin, http.StatusOK)

	for position, collectorName := range []string{"widget", "subscribe", "traffic", "sentry"} {
		collector := harness.status().Collectors[position]
		require.Equal(testingT, collectorName, collector.Collector)
		require.GreaterOrEqual(testingT, collector.LastAcceptedAt, startedAt, collectorName)
		require.Equal(testingT, installSiteOrigin, collector.Origin, collectorName)
	}
}

func TestInstallStatusIgnoresTheTrafficTestPage(testingT *testing.T) {
	harness := newInstallHarness(testingT)
	sampleVisitPath := func(pageOrigin string) string {
		query := url.Values{"site_id": {harness.site.ID}, "url": {pageOrigin + "/post"}, "referrer": {"https://loopaware.example/app/traffic-test?site_id=" + harness.site.ID}}
		return "/public/visits?" + query.Encode()
	}
	for range 20 {
		harness.send(http.MethodGet, sampleVisitPath(installSiteOrigin), nil, "", http.StatusOK)
	}
	harness.send(http.MethodGet, sampleVisitPath(installBlockedOrigin), nil, "", http.StatusForbidden)

	status := harness.status()
	require.Zero(testingT, status.Collectors[2].LastAcceptedAt)
	require.Empty(testingT, status.BlockedOrigins)

	lastHour := time.Now().UTC().Add(-time.Hour)
	require.NoError(testingT, harness.database.Create(&model.SiteVisit{ID: "installed-pixel", SiteID: harness.site.ID, URL: installSiteOrigin + "/post", OccurredAt: lastHour}).Error)
	require.Equal(testingT, lastHour.Unix(), harness.status().Collectors[2].LastAcceptedAt, "sample visits do not hide an older visit")
}

func TestInstallStatusReportsARepeatedSubscription(testingT *testing.T) {
	harness := newInstallHarness(testingT)
	subscription := map[string]any{"site_id": harness.site.ID, "email": "reader@example.com", "source_url": installSiteOrigin + "/post"}
	harness.send(http.MethodPost, "/public/subscriptions", subscription, installSiteOrigin, http.StatusOK)
	lastMonth := time.Now().UTC().Add(-30 * 24 * time.Hour)
	require.NoError(testingT, harness.database.Model(&model.Subscriber{}).Where(map[string]any{"site_id": harness.site.ID}).Updates(map[string]any{
		"status": model.SubscriberStatusUnsubscribed, "created_at": lastMonth, "consent_at": lastMonth,
	}).Error)
	require.Equal(testingT, lastMonth.Unix(), harness.status().Collectors[1].LastAcceptedAt)

	startedAt := time.Now().Unix()
	harness.send(http.MethodPost, "/public/subscriptions", subscription, installSiteOrigin, http.StatusOK)
	require.GreaterOrEqual(testingT, harness.status().Collectors[1].LastAcceptedAt, startedAt)
}

func TestInstallStatusReportsErrorsOfServerClients(testingT *testing.T) {
	for _, testCase := range []struct {
		name           string
		request        map[string]any
		expectedOrigin string
	}{
		{name: "no request"},
		{name: "relative address", request: map[string]any{"url": "/orders"}},
		{name: "structured address", request: map[string]any{"url": map[string]any{"path": "/orders"}}},
		{name: "address of another host", request: map[string]any{"url": "https://api.myblog.example/orders"}, expectedOrigin: "https://api.myblog.example"},
	} {
		testingT.Run(testCase.name, func(testingT *testing.T) {
			harness := newInstallHarness(testingT)
			sentryHandlers := api.NewSentryHandlers(harness.database, zap.NewNop(), nil, testWidgetBaseURL)
			harness.router.POST("/sentry/errors", sentryHandlers.CaptureError)
			harness.router.POST("/sentry/token/:id", func(context *gin.Context) {
				require.NoError(testingT, api.SetCurrentUser(context, &api.CurrentUser{Email: installOwnerEmail, Role: api.RoleUser}))
			}, sentryHandlers.RotateToken)
			rotated := performJSONRequest(testingT, harness.router, http.MethodPost, "/sentry/token/"+harness.site.ID, nil, nil)
			var token struct {
				IngestToken string `json:"ingest_token"`
			}
			require.NoError(testingT, json.Unmarshal(rotated.Body.Bytes(), &token))

			event := harness.errorBody("")
			event["platform"] = "go"
			event["timestamp"] = "2020-01-01T00:00:00Z"
			event["request"] = testCase.request
			startedAt := time.Now().Unix()
			captured := performJSONRequest(testingT, harness.router, http.MethodPost, "/sentry/errors", event, map[string]string{"Authorization": "Bearer " + token.IngestToken})
			require.Equal(testingT, http.StatusOK, captured.Code, captured.Body.String())

			sentry := harness.status().Collectors[3]
			require.GreaterOrEqual(testingT, sentry.LastAcceptedAt, startedAt, "the client clock does not set the time")
			require.Equal(testingT, testCase.expectedOrigin, sentry.Origin)
		})
	}
}

func TestInstallStatusOmitsOriginsThatCannotBeAllowed(testingT *testing.T) {
	harness := newInstallHarness(testingT)
	for _, origin := range []string{"https://www.myblog.example,attacker.example", "https://www.myblog.example;attacker.example", "https://www.myblog.example%C2%A0attacker.example", "chrome-extension://abcdef"} {
		harness.send(http.MethodGet, "/public/widget-config?site_id="+harness.site.ID, nil, origin, http.StatusForbidden)
	}
	require.Empty(testingT, harness.status().BlockedOrigins)
}

func TestInstallStatusReportsTheDateOfDailyCounts(testingT *testing.T) {
	harness := newInstallHarness(testingT)
	require.NoError(testingT, harness.database.Model(&harness.site).Update("traffic_profile", model.TrafficProfileAggregate).Error)
	countsPath := "/public/sites/" + harness.site.ID + "/visit-counts"
	harness.send(http.MethodPost, countsPath, map[string]any{}, installBlockedOrigin, http.StatusForbidden)
	status := harness.status()
	require.Empty(testingT, status.Collectors[2].LastAcceptedDate)
	require.Equal(testingT, []string{"traffic"}, status.BlockedOrigins[0].Collectors)

	harness.send(http.MethodPost, countsPath, map[string]any{}, installSiteOrigin, http.StatusNoContent)
	traffic := harness.status().Collectors[2]
	require.Equal(testingT, time.Now().UTC().Format("2006-01-02"), traffic.LastAcceptedDate)
	require.Zero(testingT, traffic.LastAcceptedAt, "daily counts store no time")
}

func TestInstallStatusListsABlockedOriginUntilTheOperatorAllowsIt(testingT *testing.T) {
	harness := newInstallHarness(testingT)
	harness.send(http.MethodGet, "/public/widget-config?site_id="+harness.site.ID, nil, installBlockedOrigin, http.StatusForbidden)
	harness.send(http.MethodPost, "/public/feedback", harness.feedbackBody(""), installBlockedOrigin, http.StatusForbidden)
	harness.send(http.MethodPost, "/public/subscriptions", map[string]any{"site_id": harness.site.ID, "email": "reader@example.com"}, installBlockedOrigin, http.StatusForbidden)
	harness.send(http.MethodGet, "/public/visits?site_id="+harness.site.ID+"&url="+installBlockedOrigin+"/secret?token=1", nil, "", http.StatusForbidden)
	harness.send(http.MethodPost, installErrorsPath, harness.errorBody(""), installBlockedOrigin, http.StatusForbidden)
	harness.send(http.MethodGet, "/public/widget-config?site_id="+harness.site.ID, nil, "null", http.StatusForbidden)

	status := harness.status()
	require.Len(testingT, status.BlockedOrigins, 1)
	require.Equal(testingT, installBlockedOrigin, status.BlockedOrigins[0].Origin)
	require.Equal(testingT, []string{"sentry", "subscribe", "traffic", "widget"}, status.BlockedOrigins[0].Collectors)
	require.InDelta(testingT, time.Now().Unix(), status.BlockedOrigins[0].LastRejectedAt, 5)

	harness.manage(http.MethodPatch, "", map[string]any{"widget_allowed_origins": installBlockedOrigin}, http.StatusOK)
	require.Equal(testingT, []string{"sentry", "subscribe", "traffic"}, harness.status().BlockedOrigins[0].Collectors)

	harness.manage(http.MethodPatch, "", map[string]any{"allowed_origin": installSiteOrigin + " " + installBlockedOrigin}, http.StatusOK)
	require.Empty(testingT, harness.status().BlockedOrigins)
	harness.send(http.MethodGet, "/public/widget-config?site_id="+harness.site.ID, nil, installBlockedOrigin, http.StatusOK)
}

func TestInstallStatusBoundsTheStoredOrigins(testingT *testing.T) {
	harness := newInstallHarness(testingT)
	rejected := func() []model.SiteBlockedOrigin {
		var stored []model.SiteBlockedOrigin
		require.NoError(testingT, harness.database.Order("last_rejected_at desc").Find(&stored).Error)
		return stored
	}
	for number := 1; number <= 25; number++ {
		harness.reject(fmt.Sprintf("https://site%d.example", number), fmt.Sprintf("198.51.100.%d", number))
	}
	stored := rejected()
	require.Len(testingT, stored, 20)
	require.Equal(testingT, "https://site25.example", stored[0].Origin)
	require.Equal(testingT, "https://site6.example", stored[19].Origin)

	// A repeated rejection does not write again at once.
	harness.send(http.MethodGet, "/public/widget-config?site_id="+harness.site.ID, nil, "https://site6.example", http.StatusForbidden)
	require.Equal(testingT, stored, rejected())
	require.NoError(testingT, harness.database.Model(&model.SiteBlockedOrigin{}).Where("origin = ?", "https://site6.example").Update("last_rejected_at", time.Now().UTC().Add(-time.Hour)).Error)
	harness.send(http.MethodGet, "/public/widget-config?site_id="+harness.site.ID, nil, "https://site6.example", http.StatusForbidden)
	require.Equal(testingT, "https://site6.example", rejected()[0].Origin)
	require.Len(testingT, rejected(), 20)

	require.NoError(testingT, harness.database.Model(&model.SiteBlockedOrigin{}).Where("origin <> ?", "https://site6.example").Update("last_rejected_at", time.Now().UTC().Add(-31*24*time.Hour)).Error)
	require.Len(testingT, harness.status().BlockedOrigins, 1)

	harness.manage(http.MethodDelete, "", nil, http.StatusNoContent)
	require.Empty(testingT, rejected())
}

func TestInstallStatusSlowsNewOriginsOfOneClient(testingT *testing.T) {
	harness := newInstallHarness(testingT)
	harness.reject(installBlockedOrigin, "198.51.100.1")
	for number := 1; number <= 25; number++ {
		harness.reject(fmt.Sprintf("https://junk%d.example", number), "198.51.100.1")
	}
	harness.reject("https://staging.myblog.example", "198.51.100.2")

	var origins []string
	for _, blocked := range harness.status().BlockedOrigins {
		origins = append(origins, blocked.Origin)
	}
	require.Less(testingT, len(origins), 8, "the waits of 25 new origins take hours")
	require.Contains(testingT, origins, installBlockedOrigin)
	require.Contains(testingT, origins, "https://staging.myblog.example", "another client does not wait")
}

func TestInstallStatusRequiresAccessToTheSite(testingT *testing.T) {
	harness := newInstallHarness(testingT)
	recorder := performJSONRequest(testingT, harness.router, http.MethodGet, "/api/sites/"+harness.site.ID+"/install-status", nil, map[string]string{installEmailHeader: "stranger@example.com"})
	require.Equal(testingT, http.StatusForbidden, recorder.Code)
}
