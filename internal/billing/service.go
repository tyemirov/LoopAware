// Package billing sells the commercial plans of the hosted service through Paddle.
package billing

import (
	"context"
	"errors"
	"fmt"

	sharedbilling "github.com/tyemirov/utils/billing"
	"gorm.io/gorm"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
	"github.com/MarkoPoloResearchLab/loopaware/internal/storage"
)

const (
	// FoundingAccountLimit is the number of accounts that can buy the founding price.
	FoundingAccountLimit = 10
	// CheckoutPath is the public page that opens the Paddle checkout.
	CheckoutPath = "/plan/"

	metadataApplicationKey   = "application"
	metadataApplicationValue = "loopaware"
	metadataCheckoutKey      = "checkout_id"
	metadataPlanKey          = "plan"
)

var (
	// ErrUnknownPlan reports a plan that is not for sale.
	ErrUnknownPlan = errors.New("billing: unknown plan")
	// ErrAlreadySubscribed reports an account that already has a subscription.
	ErrAlreadySubscribed = errors.New("billing: account already has a subscription")
	// ErrPaymentProcessing reports a payment that Paddle has not turned into a subscription yet.
	ErrPaymentProcessing = errors.New("billing: payment is processing")
	// ErrFoundingSoldOut reports that no founding price remains.
	ErrFoundingSoldOut = errors.New("billing: founding price is sold out")
	// ErrProvider reports a failed or invalid Paddle response.
	ErrProvider = errors.New("billing: payment provider")
)

// Account is the current billing state of one signed-in account.
type Account struct {
	// Plan is empty when the account has no subscription.
	Plan model.BillingPlan
	// SubscriptionStatus is the status that Paddle reports, such as active or past_due.
	SubscriptionStatus string
	// PaymentProcessing reports a payment without a subscription yet.
	PaymentProcessing bool
	// FoundingAvailable reports whether another account can buy the founding price.
	FoundingAvailable bool
}

// Service creates checkouts and reads subscriptions. Paddle owns the payment
// state. The database records which account opened each checkout.
type Service struct {
	database    *gorm.DB
	paddle      *sharedbilling.PaddleSubscriptionClient
	environment string
	priceIDs    map[model.BillingPlan]string
	checkoutURL string
}

// NewService connects the checkout records to the Paddle client. The service
// reads only the records of its Paddle environment. The checkout URL is the
// HTTPS page that opens Paddle.js.
func NewService(database *gorm.DB, paddle *sharedbilling.PaddleSubscriptionClient, environment string, priceIDs map[model.BillingPlan]string, checkoutURL string) *Service {
	return &Service{database: database, paddle: paddle, environment: environment, priceIDs: priceIDs, checkoutURL: checkoutURL}
}

// Account reads the current billing state from Paddle.
func (service *Service) Account(ctx context.Context, userEmail string) (Account, error) {
	foundingAccounts, err := service.foundingAccounts(ctx)
	if err != nil {
		return Account{}, err
	}
	account := Account{FoundingAvailable: len(foundingAccounts) < FoundingAccountLimit}
	var checkouts []model.BillingCheckout
	if err := service.database.WithContext(ctx).
		Where(map[string]any{"environment": service.environment, "user_email": userEmail}).
		Order("created_at desc").
		Find(&checkouts).Error; err != nil {
		return Account{}, fmt.Errorf("list billing checkouts: %w", err)
	}
	for _, checkout := range checkouts {
		if checkout.SubscriptionID == "" {
			subscriptionID, processing, err := service.resolvePayment(ctx, checkout)
			if err != nil {
				return Account{}, err
			}
			account.PaymentProcessing = account.PaymentProcessing || processing
			if subscriptionID == "" {
				continue
			}
			checkout.SubscriptionID = subscriptionID
		}
		subscription, err := service.paddle.GetSubscription(ctx, checkout.SubscriptionID)
		if err != nil {
			return Account{}, fmt.Errorf("%w: %w", ErrProvider, err)
		}
		if subscription.Status == sharedbilling.PaddleSubscriptionStatusCanceled {
			continue
		}
		account.Plan = checkout.Plan
		account.SubscriptionStatus = subscription.Status
		return account, nil
	}
	return account, nil
}

// CreateCheckout returns the Paddle transaction that the checkout page opens.
// An account that closed an unpaid checkout for the same price gets it again.
func (service *Service) CreateCheckout(ctx context.Context, userEmail string, plan model.BillingPlan) (string, error) {
	priceID, forSale := service.priceIDs[plan]
	if !forSale {
		return "", fmt.Errorf("%w: %q", ErrUnknownPlan, plan)
	}
	account, err := service.Account(ctx, userEmail)
	if err != nil {
		return "", err
	}
	if account.Plan != "" {
		return "", ErrAlreadySubscribed
	}
	if account.PaymentProcessing {
		return "", ErrPaymentProcessing
	}
	if plan == model.BillingPlanBusinessFounding {
		if !account.FoundingAvailable {
			return "", ErrFoundingSoldOut
		}
		if err := service.confirmFoundingPlace(ctx); err != nil {
			return "", err
		}
	}

	var unpaid []model.BillingCheckout
	if err := service.database.WithContext(ctx).
		Where(map[string]any{"environment": service.environment, "user_email": userEmail, "plan": plan, "price_id": priceID, "subscription_id": ""}).
		Limit(1).
		Find(&unpaid).Error; err != nil {
		return "", fmt.Errorf("find unpaid billing checkout: %w", err)
	}
	if len(unpaid) > 0 {
		return unpaid[0].TransactionID, nil
	}

	checkout := model.BillingCheckout{ID: storage.NewID(), UserEmail: userEmail, Environment: service.environment, Plan: plan, PriceID: priceID}
	transaction, err := service.paddle.CreateCheckout(ctx, sharedbilling.PaddleSubscriptionCheckoutInput{
		PriceID:     priceID,
		CheckoutURL: service.checkoutURL,
		Metadata: map[string]string{
			metadataApplicationKey: metadataApplicationValue,
			metadataCheckoutKey:    checkout.ID,
			metadataPlanKey:        string(plan),
		},
	})
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrProvider, err)
	}
	checkout.TransactionID = transaction.ID
	if err := service.database.WithContext(ctx).Create(&checkout).Error; err != nil {
		return "", fmt.Errorf("save billing checkout %s: %w", checkout.ID, err)
	}
	return transaction.ID, nil
}

// resolvePayment returns the subscription that a checkout started. It saves a
// new subscription and removes a checkout that can no longer accept payment.
func (service *Service) resolvePayment(ctx context.Context, checkout model.BillingCheckout) (string, bool, error) {
	transaction, err := service.paddle.GetTransaction(ctx, checkout.TransactionID)
	if err != nil {
		return "", false, fmt.Errorf("%w: %w", ErrProvider, err)
	}
	if transaction.SubscriptionID != "" {
		if err := service.database.WithContext(ctx).
			Model(&model.BillingCheckout{}).
			Where(map[string]any{"id": checkout.ID}).
			Update("subscription_id", transaction.SubscriptionID).Error; err != nil {
			return "", false, fmt.Errorf("save subscription for billing checkout %s: %w", checkout.ID, err)
		}
		return transaction.SubscriptionID, false, nil
	}
	switch transaction.Status {
	case sharedbilling.PaddleTransactionStatusPaid, sharedbilling.PaddleTransactionStatusCompleted:
		return "", true, nil
	case sharedbilling.PaddleTransactionStatusCanceled:
		if err := service.database.WithContext(ctx).
			Delete(&model.BillingCheckout{}, map[string]any{"id": checkout.ID}).Error; err != nil {
			return "", false, fmt.Errorf("remove canceled billing checkout %s: %w", checkout.ID, err)
		}
	}
	return "", false, nil
}

// foundingAccounts returns every account with a saved founding subscription, so
// a cancellation does not put its place back on sale.
func (service *Service) foundingAccounts(ctx context.Context) (map[string]struct{}, error) {
	var userEmails []string
	if err := service.database.WithContext(ctx).
		Model(&model.BillingCheckout{}).
		Where(map[string]any{"environment": service.environment, "plan": model.BillingPlanBusinessFounding}).
		Not(map[string]any{"subscription_id": ""}).
		Distinct().
		Pluck("user_email", &userEmails).Error; err != nil {
		return nil, fmt.Errorf("list founding accounts: %w", err)
	}
	accounts := make(map[string]struct{}, len(userEmails))
	for _, userEmail := range userEmails {
		accounts[userEmail] = struct{}{}
	}
	return accounts, nil
}

// confirmFoundingPlace reads every unresolved founding checkout from Paddle
// before a sale, because a customer can pay and never open the plan page again.
func (service *Service) confirmFoundingPlace(ctx context.Context) error {
	var unresolved []model.BillingCheckout
	if err := service.database.WithContext(ctx).
		Where(map[string]any{"environment": service.environment, "plan": model.BillingPlanBusinessFounding, "subscription_id": ""}).
		Find(&unresolved).Error; err != nil {
		return fmt.Errorf("list unresolved founding checkouts: %w", err)
	}
	var processingEmails []string
	for _, checkout := range unresolved {
		_, processing, err := service.resolvePayment(ctx, checkout)
		if err != nil {
			return err
		}
		if processing {
			processingEmails = append(processingEmails, checkout.UserEmail)
		}
	}
	accounts, err := service.foundingAccounts(ctx)
	if err != nil {
		return err
	}
	for _, userEmail := range processingEmails {
		accounts[userEmail] = struct{}{}
	}
	if len(accounts) >= FoundingAccountLimit {
		return ErrFoundingSoldOut
	}
	return nil
}
