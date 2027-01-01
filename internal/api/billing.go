package api

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/MarkoPoloResearchLab/loopaware/internal/billing"
	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
)

const (
	errorValueBillingDisabled          = "billing_disabled"
	errorValueBillingUnavailable       = "billing_unavailable"
	errorValueBillingUnknownPlan       = "unknown_plan"
	errorValueBillingAlreadySubscribed = "already_subscribed"
	errorValueBillingPaymentProcessing = "payment_processing"
	errorValueBillingFoundingSoldOut   = "founding_sold_out"
)

// BillingPublicConfig holds the Paddle values that the checkout page needs.
type BillingPublicConfig struct {
	Environment       string
	ClientToken       string
	CustomerPortalURL string
}

// BillingHandlers serves the plan page of a signed-in account.
type BillingHandlers struct {
	logger       *zap.Logger
	service      *billing.Service
	publicConfig BillingPublicConfig
}

type billingAccountResponse struct {
	Enabled           bool              `json:"enabled"`
	Environment       string            `json:"environment"`
	ClientToken       string            `json:"client_token"`
	PortalURL         string            `json:"portal_url"`
	Plan              model.BillingPlan `json:"plan"`
	Status            string            `json:"status"`
	PaymentProcessing bool              `json:"payment_processing"`
	FoundingAvailable bool              `json:"founding_available"`
}

type billingCheckoutRequest struct {
	Plan model.BillingPlan `json:"plan"`
}

type billingCheckoutResponse struct {
	TransactionID string `json:"transaction_id"`
}

// NewBillingHandlers creates the billing handlers. A nil service means that
// this installation does not sell plans.
func NewBillingHandlers(logger *zap.Logger, service *billing.Service, publicConfig BillingPublicConfig) *BillingHandlers {
	return &BillingHandlers{logger: logger, service: service, publicConfig: publicConfig}
}

// Account returns the plan of the signed-in account and the checkout settings.
func (handlers *BillingHandlers) Account(context *gin.Context) {
	currentUser, ok := CurrentUserFromContext(context)
	if !ok {
		context.JSON(http.StatusUnauthorized, gin.H{jsonKeyError: authErrorUnauthorized})
		return
	}
	if handlers.service == nil {
		context.JSON(http.StatusOK, billingAccountResponse{})
		return
	}
	account, err := handlers.service.Account(context.Request.Context(), currentUser.normalizedEmail())
	if err != nil {
		handlers.respondToFailure(context, err)
		return
	}
	context.JSON(http.StatusOK, billingAccountResponse{
		Enabled:           true,
		Environment:       handlers.publicConfig.Environment,
		ClientToken:       handlers.publicConfig.ClientToken,
		PortalURL:         handlers.publicConfig.CustomerPortalURL,
		Plan:              account.Plan,
		Status:            account.SubscriptionStatus,
		PaymentProcessing: account.PaymentProcessing,
		FoundingAvailable: account.FoundingAvailable,
	})
}

// CreateCheckout opens an unpaid checkout for one plan.
func (handlers *BillingHandlers) CreateCheckout(context *gin.Context) {
	currentUser, ok := CurrentUserFromContext(context)
	if !ok {
		context.JSON(http.StatusUnauthorized, gin.H{jsonKeyError: authErrorUnauthorized})
		return
	}
	if handlers.service == nil {
		context.JSON(http.StatusNotFound, gin.H{jsonKeyError: errorValueBillingDisabled})
		return
	}
	var payload billingCheckoutRequest
	if bindErr := context.ShouldBindJSON(&payload); bindErr != nil {
		context.JSON(http.StatusBadRequest, gin.H{jsonKeyError: errorValueInvalidJSON})
		return
	}
	transactionID, err := handlers.service.CreateCheckout(context.Request.Context(), currentUser.normalizedEmail(), payload.Plan)
	if err != nil {
		handlers.respondToFailure(context, err)
		return
	}
	context.JSON(http.StatusCreated, billingCheckoutResponse{TransactionID: transactionID})
}

func (handlers *BillingHandlers) respondToFailure(context *gin.Context, err error) {
	status, errorValue := http.StatusInternalServerError, errorValueQueryFailed
	switch {
	case errors.Is(err, billing.ErrUnknownPlan):
		status, errorValue = http.StatusBadRequest, errorValueBillingUnknownPlan
	case errors.Is(err, billing.ErrAlreadySubscribed):
		status, errorValue = http.StatusConflict, errorValueBillingAlreadySubscribed
	case errors.Is(err, billing.ErrPaymentProcessing):
		status, errorValue = http.StatusConflict, errorValueBillingPaymentProcessing
	case errors.Is(err, billing.ErrFoundingSoldOut):
		status, errorValue = http.StatusConflict, errorValueBillingFoundingSoldOut
	case errors.Is(err, billing.ErrProvider):
		status, errorValue = http.StatusBadGateway, errorValueBillingUnavailable
	}
	if status >= http.StatusInternalServerError {
		handlers.logger.Error("billing_request_failed", zap.String("error_value", errorValue), zap.Error(err))
	}
	context.JSON(status, gin.H{jsonKeyError: errorValue})
}
