package api_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MarkoPoloResearchLab/loopaware/internal/api"
	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
)

func TestVisitStatsTopPageAddresses(testingT *testing.T) {
	harness := newSiteTestHarness(testingT)
	site := insertSite(testingT, harness.database, "Page addresses", "https://WWW.example.com/ app://loopaware https://my_docs.example", testUserEmailAddress)
	require.NoError(testingT, harness.database.Model(&site).Updates(&model.Site{TrafficAllowedOrigins: "https://shop.example"}).Error)
	now := time.Now().UTC()
	add := func(url string, age time.Duration, bot bool) {
		visit, err := model.NewSiteVisit(model.SiteVisitInput{SiteID: site.ID, URL: url, Occurred: now.Add(-age), IsBot: bot})
		require.NoError(testingT, err)
		require.NoError(testingT, harness.database.Create(&visit).Error)
	}
	cyrillicPath := "/a" + strings.Repeat("ж", 170)
	longPath := "/" + strings.Repeat("a", 350)
	add("https://www.example.com/", time.Minute, false)
	add("https://www.example.com/docs", 2*time.Minute, false)
	add("https://www.example.com/docs/?token=secret#part", time.Minute, false)
	add("https://www.example.com/docs", 0, true)
	add("https://www.example.com/files/a%2Fb", time.Minute, false)
	add("https://shop.example/cart", time.Minute, false)
	add("https://www.example.com/moved", 8*24*time.Hour, false)
	add("https://evil.example/moved", time.Minute, false)
	add("https://www.example.com.evil.example/spoofed", time.Minute, false)
	add("https://www.example.com@evil.example/userinfo", time.Minute, false)
	add("https://myxdocs.example/wildcard", time.Minute, false)
	add("https://www.example.com"+longPath, time.Minute, false)
	add("https://www.example.com"+cyrillicPath, time.Minute, false)

	router := gin.New()
	router.Use(func(context *gin.Context) {
		context.Set(testSessionContextKey, &api.CurrentUser{Email: testUserEmailAddress, Role: api.RoleUser})
	})
	router.GET("/api/sites/:id/visits/stats", harness.handlers.VisitStats)
	server := httptest.NewServer(router)
	defer server.Close()
	addresses := func(interval string) map[string]any {
		testingT.Helper()
		response, err := server.Client().Get(server.URL + "/api/sites/" + site.ID + "/visits/stats?interval=" + interval)
		require.NoError(testingT, err)
		defer response.Body.Close()
		require.Equal(testingT, http.StatusOK, response.StatusCode)
		var payload struct {
			TopPages []map[string]any `json:"top_pages"`
		}
		require.NoError(testingT, json.NewDecoder(response.Body).Decode(&payload))
		result := make(map[string]any, len(payload.TopPages))
		for _, page := range payload.TopPages {
			require.Contains(testingT, page, "url")
			result[page["path"].(string)] = page["url"]
		}
		return result
	}

	expected := map[string]any{
		"/":                "https://www.example.com/",
		"/docs":            "https://www.example.com/docs/",
		"/files/a/b":       "https://www.example.com/files/a%2Fb",
		"/cart":            "https://shop.example/cart",
		"/moved":           "https://www.example.com/moved",
		"/spoofed":         nil,
		"/userinfo":        nil,
		"/wildcard":        nil,
		longPath[:300]:     "https://www.example.com" + longPath,
		cyrillicPath[:300]: nil,
	}
	require.Equal(testingT, expected, addresses("all"))
	// The visit at the allowed origin is older than the interval.
	expected["/moved"] = nil
	require.Equal(testingT, expected, addresses("7days"))
}

func TestVisitStatsReportsPageAddressFailure(testingT *testing.T) {
	harness := newSiteTestHarness(testingT)
	site := insertSite(testingT, harness.database, "Address failure", "https://failure.example", testUserEmailAddress)
	visit, err := model.NewSiteVisit(model.SiteVisitInput{SiteID: site.ID, URL: "https://failure.example/pricing"})
	require.NoError(testingT, err)
	require.NoError(testingT, harness.database.Create(&visit).Error)
	failures := 0
	require.NoError(testingT, harness.database.Callback().Query().Before("gorm:query").Register("fail_page_address", func(database *gorm.DB) {
		if _, ok := database.Statement.Dest.(*[]model.SiteVisit); ok {
			failures++
			_ = database.AddError(errors.New("page address failed"))
		}
	}))
	router := gin.New()
	router.Use(func(context *gin.Context) {
		context.Set(testSessionContextKey, &api.CurrentUser{Email: testUserEmailAddress, Role: api.RoleUser})
	})
	router.GET("/api/sites/:id/visits/stats", harness.handlers.VisitStats)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/sites/"+site.ID+"/visits/stats", nil))
	require.Equal(testingT, http.StatusServiceUnavailable, recorder.Code)
	require.JSONEq(testingT, `{"error":"storage_unavailable"}`, recorder.Body.String())
	require.Equal(testingT, 1, failures)
}
