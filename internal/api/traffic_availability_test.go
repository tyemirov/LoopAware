package api_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/MarkoPoloResearchLab/loopaware/internal/api"
	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
)

func TestTrafficAvailability(testingT *testing.T) {
	for _, scenario := range []struct {
		name, table, path string
		owner             bool
	}{
		{"unknown result is not missing", "sites", "/visits/stats", true},
		{"team lookup is not denial", "site_team_members", "/visits/stats", false},
		{"failed count is not zero", "site_visits", "/visits/stats", true},
		{"failed summary is not zero", "site_visits", "", true},
		{"failed totals are not zero", "site_visit_counts", "", true},
		{"failed collection lookup", "sites", "pixel", true},
	} {
		testingT.Run(scenario.name, func(testingT *testing.T) {
			harness := newSiteTestHarness(testingT)
			site := insertSite(testingT, harness.database, "Traffic availability", testVisitOrigin, testUserEmailAddress)
			fail := func(db *gorm.DB) {
				if db.Statement.Table == scenario.table {
					db.AddError(errors.New("private storage failure"))
				}
			}
			require.NoError(testingT, harness.database.Callback().Query().Before("gorm:query").Register("traffic_failure", fail))
			require.NoError(testingT, harness.database.Callback().Row().Before("gorm:row").Register("traffic_failure", fail))
			router := gin.New()
			sender := &recordingEmailSender{}
			alerts, stop := api.NewStorageAlerts(zap.NewNop(), sender, []string{testAdminEmailAddress})
			testingT.Cleanup(stop)
			router.Use(alerts, func(request *gin.Context) {
				email := testUserEmailAddress
				if !scenario.owner {
					email = "nonmember@example.com"
				}
				request.Set(testSessionContextKey, &api.CurrentUser{Email: email, Role: api.RoleUser})
			})
			collector := api.NewPublicHandlers(harness.database, zap.NewNop(), nil, nil, nil, nil, false, testVisitOrigin, "traffic-test", nil, api.VisitCollectionPolicy{})
			router.GET(testVisitPath, collector.CollectVisit)
			router.GET("/api/sites", harness.handlers.ListSites)
			router.GET("/api/sites/:id/visits/stats", harness.handlers.VisitStats)
			server := httptest.NewServer(router)
			defer server.Close()
			path := "/api/sites"
			switch scenario.path {
			case "pixel":
				path = testVisitQueryPrefix + site.ID + "&url=" + testVisitOriginPage
			case "":
			default:
				path += "/" + site.ID + scenario.path
			}
			response, err := server.Client().Get(server.URL + path)
			require.NoError(testingT, err)
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			require.NoError(testingT, err)
			require.Equal(testingT, http.StatusServiceUnavailable, response.StatusCode, string(body))
			require.Equal(testingT, "no-store", response.Header.Get("Cache-Control"))
			require.JSONEq(testingT, `{"error":"storage_unavailable"}`, string(body))
			require.Eventually(testingT, func() bool { return sender.CallCount() == 1 }, time.Second, time.Millisecond)
		})
	}
}

// A manager bypasses the membership table. Their successful report cannot
// clear an incident that still prevents a team member from opening it.
func TestTrafficAvailabilityMembershipRecovery(testingT *testing.T) {
	harness := newSiteTestHarness(testingT)
	site := insertSite(testingT, harness.database, "Team traffic", testVisitOrigin, testUserEmailAddress)
	member, err := model.NewSiteTeamMember(model.SiteTeamMemberInput{SiteID: site.ID, Email: "team@example.com", AddedByEmail: testUserEmailAddress})
	require.NoError(testingT, err)
	require.NoError(testingT, harness.database.Create(&member).Error)
	var outage atomic.Bool
	require.NoError(testingT, harness.database.Callback().Query().Before("gorm:query").Register("membership_failure", func(db *gorm.DB) {
		if db.Statement.Table == "site_team_members" && outage.Load() {
			db.AddError(io.ErrClosedPipe)
		}
	}))
	sender := &recordingEmailSender{}
	alerts, stop := api.NewStorageAlerts(zap.NewNop(), sender, []string{testAdminEmailAddress})
	defer stop()
	router := gin.New()
	router.Use(alerts, func(request *gin.Context) {
		request.Set(testSessionContextKey, &api.CurrentUser{Email: request.GetHeader("X-Test-User"), Role: api.RoleUser})
	})
	router.GET("/api/sites/:id/visits/stats", harness.handlers.VisitStats)
	router.GET("/api/sites/:id/subscribers", harness.handlers.ListSubscribers)
	server := httptest.NewServer(router)
	defer server.Close()
	check := func(email, suffix string, status int) {
		testingT.Helper()
		request, err := http.NewRequest(http.MethodGet, server.URL+"/api/sites/"+site.ID+"/"+suffix, nil)
		require.NoError(testingT, err)
		request.Header.Set("X-Test-User", email)
		response, err := server.Client().Do(request)
		require.NoError(testingT, err)
		defer response.Body.Close()
		require.Equal(testingT, status, response.StatusCode)
	}
	outage.Store(true)
	check(member.Email, "visits/stats", 503)
	require.Eventually(testingT, func() bool { return sender.CallCount() == 1 }, time.Second, time.Millisecond)
	check(testUserEmailAddress, "visits/stats", 200)
	check(member.Email, "visits/stats", 503)
	check(member.Email, "subscribers", 503)
	require.Equal(testingT, 1, sender.CallCount())
	outage.Store(false)
	check(member.Email, "subscribers", 200)
	check("other@example.com", "visits/stats", 403)
	outage.Store(true)
	check(member.Email, "subscribers", 503)
	require.Eventually(testingT, func() bool { return sender.CallCount() == 2 }, time.Second, time.Millisecond)
	require.Equal(testingT, 2, sender.CallCount())
}
