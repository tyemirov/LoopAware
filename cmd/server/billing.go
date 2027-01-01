package main

import (
	"fmt"

	sharedbilling "github.com/tyemirov/utils/billing"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/MarkoPoloResearchLab/loopaware/internal/api"
	"github.com/MarkoPoloResearchLab/loopaware/internal/billing"
	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
	"github.com/MarkoPoloResearchLab/loopaware/internal/serverconfig"
)

// newBillingHandlers connects Paddle when the configuration sells plans.
func newBillingHandlers(database *gorm.DB, logger *zap.Logger, configuration *serverconfig.Billing, websiteOrigin string) (*api.BillingHandlers, error) {
	if configuration == nil {
		return api.NewBillingHandlers(logger, nil, api.BillingPublicConfig{}), nil
	}
	paddle, err := sharedbilling.NewPaddleSubscriptionClient(configuration.Environment, configuration.APIKey, "", nil)
	if err != nil {
		return nil, fmt.Errorf("configure billing: %w", err)
	}
	service := billing.NewService(database, paddle, configuration.Environment, map[model.BillingPlan]string{
		model.BillingPlanPro:              configuration.PriceIDs.Pro,
		model.BillingPlanBusiness:         configuration.PriceIDs.Business,
		model.BillingPlanBusinessFounding: configuration.PriceIDs.BusinessFounding,
	}, websiteOrigin+billing.CheckoutPath)
	return api.NewBillingHandlers(logger, service, api.BillingPublicConfig{
		Environment:       configuration.Environment,
		ClientToken:       configuration.ClientToken,
		CustomerPortalURL: configuration.CustomerPortalURL,
	}), nil
}
