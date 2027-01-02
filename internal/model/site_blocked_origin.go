package model

import "time"

// SiteCollector names one public client that sends data to a site.
type SiteCollector string

const (
	SiteCollectorWidget    SiteCollector = "widget"
	SiteCollectorSubscribe SiteCollector = "subscribe"
	SiteCollectorTraffic   SiteCollector = "traffic"
	SiteCollectorSentry    SiteCollector = "sentry"
)

// SiteBlockedOrigin records the last request that a collector rejected because
// its origin is not allowed. It holds no visitor data.
type SiteBlockedOrigin struct {
	SiteID         string        `gorm:"primaryKey"`
	Collector      SiteCollector `gorm:"primaryKey"`
	Origin         string        `gorm:"primaryKey"`
	LastRejectedAt time.Time     `gorm:"not null"`
}
