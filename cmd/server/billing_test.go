package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/MarkoPoloResearchLab/loopaware/internal/api"
	"github.com/MarkoPoloResearchLab/loopaware/internal/serverconfig"
	"github.com/MarkoPoloResearchLab/loopaware/internal/storage"
	"github.com/MarkoPoloResearchLab/loopaware/internal/testutil"
)

func TestBillingFollowsTheServerConfiguration(testingT *testing.T) {
	database, openErr := storage.OpenDatabase(testutil.NewSQLiteTestDatabase(testingT).Configuration())
	require.NoError(testingT, openErr)
	require.NoError(testingT, storage.AutoMigrate(database))
	configuration := serverconfig.Billing{
		Environment:       "sandbox",
		APIKey:            "pdl_sdbx_test",
		ClientToken:       "test_token",
		CustomerPortalURL: "https://portal.example/cpl_1",
		PriceIDs:          serverconfig.BillingPriceIDs{Pro: "pri_pro", Business: "pri_business", BusinessFounding: "pri_founding"},
	}

	for name, testCase := range map[string]struct {
		configuration    *serverconfig.Billing
		expectedResponse string
	}{
		"off": {nil, `"enabled":false`},
		"on":  {&configuration, `"enabled":true`},
	} {
		testingT.Run(name, func(testingT *testing.T) {
			handlers, handlersErr := newBillingHandlers(database, zap.NewNop(), testCase.configuration, "https://loopaware.example")
			require.NoError(testingT, handlersErr)
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodGet, apiRoutePrefix+apiRouteBilling, nil)
			require.NoError(testingT, api.SetCurrentUser(context, &api.CurrentUser{Email: "customer@example.com", Role: api.RoleUser}))
			handlers.Account(context)
			require.Equal(testingT, http.StatusOK, recorder.Code)
			require.Contains(testingT, recorder.Body.String(), testCase.expectedResponse)
			require.NotContains(testingT, recorder.Body.String(), configuration.APIKey)
		})
	}

	configuration.Environment = "staging"
	_, handlersErr := newBillingHandlers(database, zap.NewNop(), &configuration, "https://loopaware.example")
	require.Error(testingT, handlersErr)
}
