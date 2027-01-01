package model

import "time"

// BillingPlan identifies one commercial plan of the hosted service.
type BillingPlan string

const (
	// BillingPlanPro licenses an account for its own commercial projects.
	BillingPlanPro BillingPlan = "pro"
	// BillingPlanBusiness licenses an account for its clients' sites.
	BillingPlanBusiness BillingPlan = "business"
	// BillingPlanBusinessFounding is the Business plan at the founding price.
	BillingPlanBusinessFounding BillingPlan = "business_founding"
)

// BillingCheckout links one Paddle checkout to the account that opened it.
// SubscriptionID is empty until the customer pays. Environment is the Paddle
// environment that issued the transaction and subscription IDs.
type BillingCheckout struct {
	ID             string      `gorm:"primaryKey"`
	UserEmail      string      `gorm:"not null;index"`
	Environment    string      `gorm:"not null"`
	Plan           BillingPlan `gorm:"not null;index"`
	PriceID        string      `gorm:"not null"`
	TransactionID  string      `gorm:"not null;uniqueIndex"`
	SubscriptionID string      `gorm:"not null"`
	CreatedAt      time.Time   `gorm:"autoCreateTime"`
	UpdatedAt      time.Time   `gorm:"autoUpdateTime"`
}
