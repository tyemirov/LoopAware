package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	sharedbilling "github.com/tyemirov/utils/billing"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/MarkoPoloResearchLab/loopaware/internal/api"
	"github.com/MarkoPoloResearchLab/loopaware/internal/billing"
	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
	"github.com/MarkoPoloResearchLab/loopaware/internal/storage"
	"github.com/MarkoPoloResearchLab/loopaware/internal/testutil"
)

const (
	billingAccountPath   = "/api/billing"
	billingCheckoutsPath = "/api/billing/checkouts"
	billingCustomerEmail = "customer@example.com"
	billingPageURL       = "https://loopaware.example/plan/"
)

// paddleServer is a local HTTP stand-in for the Paddle API.
type paddleServer struct {
	testingT      *testing.T
	transactions  map[string]map[string]any
	subscriptions map[string]map[string]any
	created       []map[string]any
	failing       bool
}

func newPaddleServer(testingT *testing.T) (*paddleServer, *sharedbilling.PaddleSubscriptionClient) {
	testingT.Helper()
	paddle := &paddleServer{testingT: testingT, transactions: map[string]map[string]any{}, subscriptions: map[string]map[string]any{}}
	server := httptest.NewServer(paddle)
	testingT.Cleanup(server.Close)
	client, err := sharedbilling.NewPaddleSubscriptionClient("sandbox", "pdl_sdbx_test", server.URL, server.Client())
	require.NoError(testingT, err)
	return paddle, client
}

func (paddle *paddleServer) ServeHTTP(responseWriter http.ResponseWriter, request *http.Request) {
	responseWriter.Header().Set("Content-Type", "application/json")
	if paddle.failing {
		http.Error(responseWriter, `{"error":{"code":"forbidden"}}`, http.StatusForbidden)
		return
	}
	resourceID := request.URL.Path[strings.LastIndex(request.URL.Path, "/")+1:]
	var resource map[string]any
	switch {
	case request.Method == http.MethodPost && request.URL.Path == "/transactions":
		var payload map[string]any
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			paddle.testingT.Errorf("decode Paddle checkout: %v", err)
		}
		paddle.created = append(paddle.created, payload)
		resourceID = fmt.Sprintf("txn_%d", len(paddle.created))
		paddle.transactions[resourceID] = paddleTransaction(resourceID, "draft", "")
		resource = paddle.transactions[resourceID]
		responseWriter.WriteHeader(http.StatusCreated)
	case strings.HasPrefix(request.URL.Path, "/transactions/"):
		resource = paddle.transactions[resourceID]
	case strings.HasPrefix(request.URL.Path, "/subscriptions/"):
		resource = paddle.subscriptions[resourceID]
	}
	if resource == nil {
		http.Error(responseWriter, `{"error":{"code":"not_found"}}`, http.StatusNotFound)
		return
	}
	if err := json.NewEncoder(responseWriter).Encode(map[string]any{"data": resource}); err != nil {
		paddle.testingT.Errorf("encode Paddle response: %v", err)
	}
}

func (paddle *paddleServer) pay(transactionID string, subscriptionID string) {
	paddle.transactions[transactionID] = paddleTransaction(transactionID, "completed", subscriptionID)
	paddle.subscriptions[subscriptionID] = map[string]any{"id": subscriptionID, "status": "active"}
}

func paddleTransaction(transactionID string, status string, subscriptionID string) map[string]any {
	return map[string]any{
		"id":              transactionID,
		"status":          status,
		"subscription_id": subscriptionID,
		"details":         map[string]any{"totals": map[string]any{"grand_total": "3900"}},
	}
}

type billingFixture struct {
	testingT *testing.T
	paddle   *paddleServer
	database *gorm.DB
	router   *gin.Engine
}

func newBillingFixture(testingT *testing.T) billingFixture {
	testingT.Helper()
	database, err := storage.OpenDatabase(testutil.NewSQLiteTestDatabase(testingT).Configuration())
	require.NoError(testingT, err)
	require.NoError(testingT, storage.AutoMigrate(database))
	return newBillingFixtureForEnvironment(testingT, database, "sandbox")
}

func newBillingFixtureForEnvironment(testingT *testing.T, database *gorm.DB, environment string) billingFixture {
	testingT.Helper()
	paddle, client := newPaddleServer(testingT)
	service := billing.NewService(database, client, environment, map[model.BillingPlan]string{
		model.BillingPlanPro:              "pri_pro",
		model.BillingPlanBusiness:         "pri_business",
		model.BillingPlanBusinessFounding: "pri_founding",
	}, billingPageURL)
	handlers := api.NewBillingHandlers(zap.NewNop(), service, api.BillingPublicConfig{
		Environment:       environment,
		ClientToken:       "test_token",
		CustomerPortalURL: "https://portal.example/cpl_1",
	})
	return billingFixture{testingT: testingT, paddle: paddle, database: database, router: billingRouter(testingT, handlers)}
}

func billingRouter(testingT *testing.T, handlers *api.BillingHandlers) *gin.Engine {
	testingT.Helper()
	router := gin.New()
	router.Use(func(context *gin.Context) {
		require.NoError(testingT, api.SetCurrentUser(context, &api.CurrentUser{Email: context.GetHeader("X-Test-Email"), Role: api.RoleUser}))
	})
	router.GET(billingAccountPath, handlers.Account)
	router.POST(billingCheckoutsPath, handlers.CreateCheckout)
	return router
}

func (fixture billingFixture) account(email string) map[string]any {
	fixture.testingT.Helper()
	return fixture.request(http.MethodGet, billingAccountPath, nil, email, http.StatusOK)
}

func (fixture billingFixture) buy(email string, plan model.BillingPlan, expectedStatus int) map[string]any {
	fixture.testingT.Helper()
	return fixture.request(http.MethodPost, billingCheckoutsPath, map[string]any{"plan": plan}, email, expectedStatus)
}

func (fixture billingFixture) request(method string, path string, body any, email string, expectedStatus int) map[string]any {
	fixture.testingT.Helper()
	recorder := performJSONRequest(fixture.testingT, fixture.router, method, path, body, map[string]string{"X-Test-Email": email})
	require.Equal(fixture.testingT, expectedStatus, recorder.Code, recorder.Body.String())
	var payload map[string]any
	require.NoError(fixture.testingT, json.Unmarshal(recorder.Body.Bytes(), &payload))
	return payload
}

func TestBillingSellsAPlanFromCheckoutToCancellation(testingT *testing.T) {
	fixture := newBillingFixture(testingT)
	require.Equal(testingT, map[string]any{
		"enabled": true, "environment": "sandbox", "client_token": "test_token", "portal_url": "https://portal.example/cpl_1",
		"plan": "", "status": "", "payment_processing": false, "founding_available": true,
	}, fixture.account(billingCustomerEmail))

	// The session address keeps its case, and the account stays the same.
	require.Equal(testingT, "txn_1", fixture.buy("Customer@Example.com", model.BillingPlanPro, http.StatusCreated)["transaction_id"])
	require.Len(testingT, fixture.paddle.created, 1)
	created := fixture.paddle.created[0]
	require.Equal(testingT, []any{map[string]any{"price_id": "pri_pro", "quantity": float64(1)}}, created["items"])
	require.Equal(testingT, map[string]any{"url": billingPageURL}, created["checkout"])
	metadata := created["custom_data"].(map[string]any)
	require.Equal(testingT, "loopaware", metadata["application"])
	require.Equal(testingT, "pro", metadata["plan"])
	require.NotContains(testingT, fmt.Sprint(created), "example.com", "Paddle collects the customer's address itself")

	// A closed checkout opens again. Another plan gets its own checkout.
	require.Equal(testingT, "txn_1", fixture.buy(billingCustomerEmail, model.BillingPlanPro, http.StatusCreated)["transaction_id"])
	require.Equal(testingT, "txn_2", fixture.buy(billingCustomerEmail, model.BillingPlanBusiness, http.StatusCreated)["transaction_id"])

	fixture.paddle.transactions["txn_2"] = paddleTransaction("txn_2", "paid", "")
	require.Equal(testingT, true, fixture.account(billingCustomerEmail)["payment_processing"])
	require.Equal(testingT, "payment_processing", fixture.buy(billingCustomerEmail, model.BillingPlanPro, http.StatusConflict)["error"])

	fixture.paddle.pay("txn_2", "sub_1")
	account := fixture.account(billingCustomerEmail)
	require.Equal(testingT, "business", account["plan"])
	require.Equal(testingT, "active", account["status"])
	require.Equal(testingT, "already_subscribed", fixture.buy(billingCustomerEmail, model.BillingPlanPro, http.StatusConflict)["error"])
	require.Empty(testingT, fixture.account("someone-else@example.com")["plan"])

	fixture.paddle.subscriptions["sub_1"]["status"] = "past_due"
	require.Equal(testingT, "past_due", fixture.account(billingCustomerEmail)["status"])

	fixture.paddle.subscriptions["sub_1"]["status"] = "canceled"
	require.Empty(testingT, fixture.account(billingCustomerEmail)["plan"])
	require.Equal(testingT, "txn_3", fixture.buy(billingCustomerEmail, model.BillingPlanBusiness, http.StatusCreated)["transaction_id"])
}

func TestBillingReplacesACanceledCheckout(testingT *testing.T) {
	fixture := newBillingFixture(testingT)
	require.Equal(testingT, "txn_1", fixture.buy(billingCustomerEmail, model.BillingPlanPro, http.StatusCreated)["transaction_id"])
	fixture.paddle.transactions["txn_1"]["status"] = "canceled"
	require.Equal(testingT, "txn_2", fixture.buy(billingCustomerEmail, model.BillingPlanPro, http.StatusCreated)["transaction_id"])
	var checkouts []model.BillingCheckout
	require.NoError(testingT, fixture.database.Find(&checkouts).Error)
	require.Len(testingT, checkouts, 1)
}

func TestBillingLimitsTheFoundingPrice(testingT *testing.T) {
	fixture := newBillingFixture(testingT)
	for accountNumber := 1; accountNumber <= billing.FoundingAccountLimit; accountNumber++ {
		email := fmt.Sprintf("agency%d@example.com", accountNumber)
		require.Equal(testingT, true, fixture.account(email)["founding_available"])
		transactionID := fixture.buy(email, model.BillingPlanBusinessFounding, http.StatusCreated)["transaction_id"].(string)
		fixture.paddle.pay(transactionID, "sub_"+transactionID)
		require.Equal(testingT, "business_founding", fixture.account(email)["plan"])
	}

	require.Equal(testingT, false, fixture.account(billingCustomerEmail)["founding_available"])
	require.Equal(testingT, "founding_sold_out", fixture.buy(billingCustomerEmail, model.BillingPlanBusinessFounding, http.StatusConflict)["error"])
	fixture.buy(billingCustomerEmail, model.BillingPlanBusiness, http.StatusCreated)

	fixture.paddle.subscriptions["sub_txn_1"]["status"] = "canceled"
	require.Empty(testingT, fixture.account("agency1@example.com")["plan"])
	require.Equal(testingT, false, fixture.account(billingCustomerEmail)["founding_available"], "a cancellation keeps its place")
}

func TestBillingCountsFoundingBuyersWhoDoNotReturn(testingT *testing.T) {
	fixture := newBillingFixture(testingT)
	for accountNumber := 1; accountNumber <= billing.FoundingAccountLimit; accountNumber++ {
		email := fmt.Sprintf("agency%d@example.com", accountNumber)
		transactionID := fixture.buy(email, model.BillingPlanBusinessFounding, http.StatusCreated)["transaction_id"].(string)
		if accountNumber == billing.FoundingAccountLimit {
			fixture.paddle.transactions[transactionID] = paddleTransaction(transactionID, "paid", "")
			continue
		}
		fixture.paddle.pay(transactionID, "sub_"+transactionID)
	}

	require.Equal(testingT, "founding_sold_out", fixture.buy(billingCustomerEmail, model.BillingPlanBusinessFounding, http.StatusConflict)["error"])
	fixture.buy(billingCustomerEmail, model.BillingPlanBusiness, http.StatusCreated)
}

func TestBillingSeparatesThePaddleEnvironments(testingT *testing.T) {
	sandbox := newBillingFixture(testingT)
	for accountNumber := 1; accountNumber <= billing.FoundingAccountLimit; accountNumber++ {
		email := fmt.Sprintf("agency%d@example.com", accountNumber)
		transactionID := sandbox.buy(email, model.BillingPlanBusinessFounding, http.StatusCreated)["transaction_id"].(string)
		sandbox.paddle.pay(transactionID, "sub_"+transactionID)
		require.Equal(testingT, "business_founding", sandbox.account(email)["plan"])
	}
	sandbox.buy(billingCustomerEmail, model.BillingPlanPro, http.StatusCreated)

	// The production account knows none of the sandbox transactions.
	production := newBillingFixtureForEnvironment(testingT, sandbox.database, "production")
	for _, email := range []string{"agency1@example.com", billingCustomerEmail} {
		account := production.account(email)
		require.Empty(testingT, account["plan"])
		require.Equal(testingT, true, account["founding_available"])
	}
}

func TestBillingReportsFailures(testingT *testing.T) {
	fixture := newBillingFixture(testingT)
	require.Equal(testingT, "unknown_plan", fixture.buy(billingCustomerEmail, "enterprise", http.StatusBadRequest)["error"])
	require.Equal(testingT, "invalid_json", fixture.request(http.MethodPost, billingCheckoutsPath, []string{"pro"}, billingCustomerEmail, http.StatusBadRequest)["error"])

	fixture.paddle.failing = true
	require.Equal(testingT, "billing_unavailable", fixture.buy(billingCustomerEmail, model.BillingPlanPro, http.StatusBadGateway)["error"])
	var checkoutCount int64
	require.NoError(testingT, fixture.database.Model(&model.BillingCheckout{}).Count(&checkoutCount).Error)
	require.Zero(testingT, checkoutCount)
}

func TestBillingStaysOffWithoutConfiguration(testingT *testing.T) {
	fixture := billingFixture{testingT: testingT, router: billingRouter(testingT, api.NewBillingHandlers(zap.NewNop(), nil, api.BillingPublicConfig{}))}
	require.Equal(testingT, false, fixture.account(billingCustomerEmail)["enabled"])
	require.Equal(testingT, "billing_disabled", fixture.buy(billingCustomerEmail, model.BillingPlanPro, http.StatusNotFound)["error"])
}
