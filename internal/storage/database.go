package storage

import (
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
	_ "modernc.org/sqlite" // Register the pure Go driver as "sqlite".

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
)

const (
	slowQueryThreshold = 200 * time.Millisecond

	// DriverNameSQLite identifies the SQLite driver implementation.
	DriverNameSQLite = "sqlite"

	errorMessageMissingDatabaseDriverName = "storage: missing database driver name"
	errorMessageUnsupportedDatabaseDriver = "storage: unsupported database driver"
	errorMessageMissingDataSourceName     = "storage: missing database data source name"
	errorMessageOpenDatabase              = "storage: open database"
	errorMessageOpenSQLiteDatabase        = "storage: open sqlite database"
)

var (
	// ErrMissingDatabaseDriverName indicates the database driver name configuration was omitted.
	ErrMissingDatabaseDriverName = errors.New(errorMessageMissingDatabaseDriverName)
	// ErrUnsupportedDatabaseDriver indicates the provided database driver is not supported.
	ErrUnsupportedDatabaseDriver = errors.New(errorMessageUnsupportedDatabaseDriver)
	// ErrMissingDataSourceName indicates the database data source name configuration was omitted.
	ErrMissingDataSourceName = errors.New(errorMessageMissingDataSourceName)
)

type databaseOpener func(Config) (*gorm.DB, error)

var databaseOpeners = map[string]databaseOpener{
	DriverNameSQLite: openSQLiteDatabase,
}

// Config captures database connection configuration.
type Config struct {
	DriverName     string
	DataSourceName string
}

// OpenDatabase opens a database connection using the configured driver and data source name.
func OpenDatabase(configuration Config) (*gorm.DB, error) {
	trimmedDriverName := strings.TrimSpace(configuration.DriverName)
	if trimmedDriverName == "" {
		return nil, ErrMissingDatabaseDriverName
	}

	opener, driverSupported := databaseOpeners[trimmedDriverName]
	if !driverSupported {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedDatabaseDriver, trimmedDriverName)
	}

	database, openErr := opener(Config{
		DriverName:     trimmedDriverName,
		DataSourceName: strings.TrimSpace(configuration.DataSourceName),
	})
	if openErr != nil {
		return nil, fmt.Errorf("%s: %w", errorMessageOpenDatabase, openErr)
	}

	return database, nil
}

func openSQLiteDatabase(configuration Config) (*gorm.DB, error) {
	if configuration.DataSourceName == "" {
		return nil, ErrMissingDataSourceName
	}

	dataSourceName, err := sqliteDataSourceName(configuration.DataSourceName)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errorMessageOpenSQLiteDatabase, err)
	}
	dialect := sqlite.New(sqlite.Config{DriverName: DriverNameSQLite, DSN: dataSourceName})
	database, openErr := gorm.Open(dialect, &gorm.Config{
		Logger: logger.New(log.Default(), logger.Config{
			LogLevel:             logger.Warn,
			SlowThreshold:        slowQueryThreshold,
			ParameterizedQueries: true,
		}),
	})
	if openErr != nil {
		return nil, fmt.Errorf("%s: %w", errorMessageOpenSQLiteDatabase, openErr)
	}

	pool, poolErr := database.DB()
	if poolErr != nil {
		return nil, fmt.Errorf("storage: get sqlite connection pool: %w", poolErr)
	}
	// Queue this process's readers and writers in the pool before they contend for the file.
	pool.SetMaxOpenConns(1)
	return database, nil
}

func sqliteDataSourceName(configured string) (string, error) {
	filename, query, _ := strings.Cut(configured, "?")
	options, err := url.ParseQuery(query)
	if err != nil {
		return "", fmt.Errorf("parse sqlite connection options: %w", err)
	}
	if options.Has("_time_integer_format") {
		return "", errors.New("sqlite integer timestamps conflict with traffic date windows")
	}
	// Preserve timestamp precision, UTC identity and calendar-day grouping.
	for _, required := range []struct{ key, value string }{
		{"_time_format", "sqlite"},
		{"_timezone", "UTC"},
	} {
		for _, configuredValue := range options[required.key] {
			if configuredValue != required.value {
				return "", fmt.Errorf("sqlite traffic date windows require %s=%s", required.key, required.value)
			}
		}
		options.Set(required.key, required.value)
	}
	return filename + "?" + options.Encode(), nil
}

// AutoMigrate runs database migrations for the storage layer models.
func AutoMigrate(database *gorm.DB) error {
	if err := dropLegacySubscriberUniqueIndex(database); err != nil {
		return err
	}
	if err := dropLegacyPortfolioTrafficScheduleUserEmailIndex(database); err != nil {
		return err
	}
	if err := database.AutoMigrate(&model.Site{}, &model.Feedback{}, &model.User{}, &model.Subscriber{}, &model.SiteVisit{}, &model.SiteVisitRollup{}, &model.SiteVisitCount{}, &model.TrafficReportSchedule{}, &model.PortfolioTrafficReportSchedule{}, &model.PortfolioTrafficReportDefinition{}, &model.PortfolioTrafficReportDefinitionSite{}, &model.SentryIssue{}, &model.SentryOccurrence{}, &model.SiteMobileApp{}, &model.SiteTeamMember{}, &model.SiteHealthMonitor{}, &model.SiteHealthEvent{}, &trafficAuditMigration{}); err != nil {
		return err
	}
	if err := backfillPortfolioTrafficReportScheduleIDs(database); err != nil {
		return err
	}
	if err := backfillSiteCreatorEmails(database); err != nil {
		return err
	}
	if err := backfillSubscriberAudienceKeys(database); err != nil {
		return err
	}
	if err := backfillSiteWidgetFeedbackVisibility(database); err != nil {
		return err
	}
	if err := backfillSiteWidgetAccentColors(database); err != nil {
		return err
	}
	return backfillFeedbackSourceKinds(database)
}

func dropLegacySubscriberUniqueIndex(database *gorm.DB) error {
	if !database.Migrator().HasIndex(&model.Subscriber{}, "idx_subscribers_site_email") {
		return nil
	}
	return database.Migrator().DropIndex(&model.Subscriber{}, "idx_subscribers_site_email")
}

func dropLegacyPortfolioTrafficScheduleUserEmailIndex(database *gorm.DB) error {
	indexNames := []string{
		"idx_portfolio_traffic_report_schedules_user_email",
		"idx_portfolio_traffic_report_schedule_user_email",
	}
	for _, indexName := range indexNames {
		if database.Migrator().HasIndex(&model.PortfolioTrafficReportSchedule{}, indexName) {
			if err := database.Migrator().DropIndex(&model.PortfolioTrafficReportSchedule{}, indexName); err != nil {
				return err
			}
		}
	}
	return nil
}

func backfillPortfolioTrafficReportScheduleIDs(database *gorm.DB) error {
	if !database.Migrator().HasColumn(&model.PortfolioTrafficReportSchedule{}, "report_id") {
		return nil
	}
	return database.Model(&model.PortfolioTrafficReportSchedule{}).
		Where(clause.Or(clause.Eq{Column: "report_id", Value: ""}, clause.Eq{Column: "report_id", Value: nil})).
		Update("report_id", model.PortfolioTrafficReportDefaultID).Error
}

func backfillSubscriberAudienceKeys(database *gorm.DB) error {
	type subscriberAudienceBackfillRecord struct {
		ID        string
		SourceURL string
	}

	var subscribers []subscriberAudienceBackfillRecord
	if err := database.Model(&model.Subscriber{}).
		Select("id", "source_url").
		Where(clause.Or(clause.IN{Column: "audience_key", Values: []any{model.SubscriberAudienceDefault, ""}}, clause.Eq{Column: "audience_key", Value: nil})).
		Find(&subscribers).Error; err != nil {
		return err
	}
	for _, subscriber := range subscribers {
		audienceKey := subscriberAudienceKeyFromSourceURL(subscriber.SourceURL)
		if err := database.Model(&model.Subscriber{}).
			Where(map[string]any{"id": subscriber.ID}).
			Update("audience_key", audienceKey).Error; err != nil {
			return err
		}
	}
	return nil
}

func subscriberAudienceKeyFromSourceURL(sourceURL string) string {
	parsedURL, parseErr := url.Parse(strings.TrimSpace(sourceURL))
	if parseErr != nil || parsedURL == nil {
		return model.SubscriberAudienceDefault
	}
	audienceKey, audienceErr := model.NormalizeSubscriberAudienceKey(parsedURL.Query().Get("waitlist_platform"))
	if audienceErr != nil {
		return model.SubscriberAudienceDefault
	}
	return audienceKey
}

// NewID generates a new globally unique identifier.
func NewID() string {
	return uuid.NewString()
}
