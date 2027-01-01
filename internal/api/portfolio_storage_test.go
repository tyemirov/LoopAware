package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
	"github.com/MarkoPoloResearchLab/loopaware/internal/storage"
)

func TestPortfolioStorageFailureAndRecovery(testingT *testing.T) {
	harness := buildTrafficReportHarness(testingT, false)
	insertTrafficReportSite(testingT, harness.database)
	aggregateSite := model.Site{
		ID: storage.NewID(), Name: "Daily", OwnerEmail: testTrafficReportOwnerEmail,
		AllowedOrigin: testTrafficReportAllowedOrigin, TrafficProfile: model.TrafficProfileAggregate,
	}
	require.NoError(testingT, harness.database.Create(&aggregateSite).Error)
	definition, err := model.NewPortfolioTrafficReportDefinition(model.PortfolioTrafficReportDefinitionInput{
		UserEmail: testTrafficReportOwnerEmail, Name: "Saved report",
	})
	require.NoError(testingT, err)
	require.NoError(testingT, harness.database.Create(&definition).Error)
	membership, err := model.NewPortfolioTrafficReportDefinitionSite(definition.ID, testTrafficReportSiteID)
	require.NoError(testingT, err)
	require.NoError(testingT, harness.database.Create(&membership).Error)

	logCore, logs := observer.New(zap.InfoLevel)
	sender := storageAlertSender(func(context.Context, string, string, string) error { return nil })
	alerts, stop := NewStorageAlerts(zap.New(logCore), sender, []string{storageFirstAdmin})
	defer stop()
	router := gin.New()
	const accountHeader = "X-Test-Account"
	router.Use(alerts, func(request *gin.Context) {
		if email := request.GetHeader(accountHeader); email != "" {
			setTrafficReportUser(request, email)
		}
	})
	const libraryPath = testVisiblePortfolioPath + "/reports"
	router.GET(testVisiblePortfolioPath, harness.handlers.GetPortfolioReport)
	router.GET(libraryPath, harness.handlers.ListPortfolioReports)
	server := httptest.NewServer(router)
	defer server.Close()
	read := func(path, email string, expectedStatus int) map[string]any {
		testingT.Helper()
		request, err := http.NewRequestWithContext(testingT.Context(), http.MethodGet, server.URL+path, nil)
		require.NoError(testingT, err)
		request.Header.Set(accountHeader, email)
		response, err := server.Client().Do(request)
		require.NoError(testingT, err)
		defer response.Body.Close()
		var payload map[string]any
		require.NoError(testingT, json.NewDecoder(response.Body).Decode(&payload))
		require.Equal(testingT, expectedStatus, response.StatusCode, "%s returned %v", path, payload)
		if expectedStatus == http.StatusServiceUnavailable {
			require.Equal(testingT, "no-store", response.Header.Get("Cache-Control"))
			require.Equal(testingT, map[string]any{"error": "storage_unavailable"}, payload)
		}
		return payload
	}

	savedPath := testVisiblePortfolioPath + "?report_id=" + definition.ID
	read(testVisiblePortfolioPath, "", http.StatusUnauthorized)
	read(libraryPath, "", http.StatusUnauthorized)
	read(testVisiblePortfolioPath+"?days=0", testTrafficReportOwnerEmail, http.StatusBadRequest)
	for _, response := range []map[string]any{
		read(testVisiblePortfolioPath+"?report_id=missing", testTrafficReportOwnerEmail, http.StatusNotFound),
		read(savedPath, testTrafficReportOtherEmail, http.StatusNotFound),
	} {
		require.Equal(testingT, errorValueUnknownPortfolioTrafficReport, response["error"])
	}
	const failureEvent = "storage_operation_failed"
	require.Zero(testingT, logs.FilterMessage(failureEvent).Len())

	for index, scenario := range []struct {
		path  string
		table any
	}{
		{testVisiblePortfolioPath, &model.Site{}},
		{testVisiblePortfolioPath + "?scope=visible", &model.SiteTeamMember{}},
		{savedPath, &model.PortfolioTrafficReportDefinition{}},
		{savedPath, &model.PortfolioTrafficReportDefinitionSite{}},
		{savedPath, &model.SiteVisit{}},
		{testVisiblePortfolioPath, &model.SiteVisitCount{}},
		{libraryPath, &model.Site{}},
		{libraryPath, &model.SiteVisit{}},
		{libraryPath, &model.PortfolioTrafficReportDefinition{}},
		{libraryPath, &model.PortfolioTrafficReportDefinitionSite{}},
	} {
		const unavailable = "unavailable_portfolio_source"
		require.NoError(testingT, harness.database.Migrator().RenameTable(scenario.table, unavailable))
		read(scenario.path, testTrafficReportOwnerEmail, http.StatusServiceUnavailable)
		read(scenario.path, testTrafficReportOwnerEmail, http.StatusServiceUnavailable)
		require.Equal(testingT, index+1, logs.FilterMessage(failureEvent).Len())
		require.NoError(testingT, harness.database.Migrator().RenameTable(unavailable, scenario.table))
		recovered := read(scenario.path, testTrafficReportOwnerEmail, http.StatusOK)
		if scenario.path == libraryPath {
			require.Len(testingT, recovered["reports"], 2)
		} else {
			require.Equal(testingT, float64(0), recovered["visit_count"])
			require.Equal(testingT, float64(0), recovered["unique_visitor_count"])
		}
	}
}

func TestPortfolioDetailedGroupsSeparateSitesAndDates(testingT *testing.T) {
	harness := buildTrafficReportHarness(testingT, false)
	insertTrafficReportSite(testingT, harness.database)
	second := model.Site{ID: storage.NewID(), Name: "Second", AllowedOrigin: testTrafficReportAllowedOrigin, OwnerEmail: testTrafficReportOwnerEmail}
	require.NoError(testingT, harness.database.Create(&second).Error)
	visitor := storage.NewID()
	recent := time.Now().UTC().Add(-time.Hour)
	for _, siteID := range []string{testTrafficReportSiteID, second.ID} {
		for _, occurred := range []time.Time{recent, recent.AddDate(0, 0, -3)} {
			visit, err := model.NewSiteVisit(model.SiteVisitInput{SiteID: siteID, URL: testTrafficReportAllowedOrigin, VisitorID: visitor, Occurred: occurred})
			require.NoError(testingT, err)
			require.NoError(testingT, harness.database.Create(&visit).Error)
		}
	}
	server := visiblePortfolioServer(testingT, harness)
	for _, scenario := range []struct {
		query string
		days  int
		views float64
	}{
		{"?days=1", 1, 2},
		{"?days=7", 7, 4},
	} {
		report := readVisiblePortfolioResponse(testingT, server, RoleUser, testVisiblePortfolioPath+scenario.query, http.StatusOK)
		require.Equal(testingT, scenario.views, report["visit_count"])
		require.Equal(testingT, float64(2), report["unique_visitor_count"])
		trend := report["trend"].([]any)
		require.Len(testingT, trend, scenario.days)
		var dailyVisitors float64
		for _, item := range trend {
			point := item.(map[string]any)
			require.Equal(testingT, point["page_views"], point["unique_visitors"])
			dailyVisitors += point["unique_visitors"].(float64)
		}
		require.Equal(testingT, scenario.views, dailyVisitors)
	}
}
