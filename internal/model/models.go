package model

import "time"

const (
	FeedbackDeliveryNone   = "no"
	FeedbackDeliveryMailed = "mailed"
	FeedbackDeliveryTexted = "texted"
)

type Site struct {
	TrafficProfile             TrafficProfile `gorm:"not null;default:detailed;check:traffic_profile IN ('detailed', 'aggregate')"`
	ID                         string         `gorm:"primaryKey"`
	Name                       string         `gorm:"not null"`
	AllowedOrigin              string         `gorm:"not null"`
	SubscribeAllowedOrigins    string
	WidgetAllowedOrigins       string
	TrafficAllowedOrigins      string
	OwnerEmail                 string
	CreatorEmail               string
	WidgetBubbleSide           string `gorm:"not null;default:right"`
	WidgetBubbleBottomOffsetPx int    `gorm:"not null;default:16"`
	WidgetAccentColor          string `gorm:"not null;default:#0d6efd"`
	WidgetShowMessageInput     bool   `gorm:"not null;default:true"`
	WidgetShowSentimentButtons bool   `gorm:"not null;default:true"`
	SentryIngestTokenHash      string
	FaviconData                []byte `gorm:"type:blob"`
	FaviconContentType         string
	FaviconFetchedAt           time.Time
	FaviconLastAttemptAt       time.Time
	FaviconOrigin              string
	CreatedAt                  time.Time `gorm:"autoCreateTime"`
	UpdatedAt                  time.Time `gorm:"autoUpdateTime"`
}

type Feedback struct {
	ID             string `gorm:"primaryKey"`
	SiteID         string `gorm:"index;index:idx_feedbacks_site_created,priority:1;not null"`
	Contact        string `gorm:"not null"`
	Message        string `gorm:"not null"`
	Sentiment      string
	IP             string
	UserAgent      string
	Delivery       string `gorm:"not null;default:no"`
	SourceKind     string `gorm:"not null;default:web_widget;index"`
	SourceURL      string
	MobileClientID string
	ScreenName     string
	ScreenPath     string
	AppPlatform    string
	AppIdentifier  string
	AppVersion     string
	AppBuild       string
	AppEnvironment string
	ContextJSON    string    `gorm:"type:text"`
	CreatedAt      time.Time `gorm:"autoCreateTime;index:idx_feedbacks_site_created,priority:2"`
}

type User struct {
	Email             string `gorm:"primaryKey"`
	Name              string `gorm:"not null"`
	PictureSourceURL  string
	AvatarContentType string
	AvatarData        []byte    `gorm:"type:blob"`
	CreatedAt         time.Time `gorm:"autoCreateTime"`
	UpdatedAt         time.Time `gorm:"autoUpdateTime"`
}
