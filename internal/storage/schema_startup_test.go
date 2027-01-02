package storage_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
	"github.com/MarkoPoloResearchLab/loopaware/internal/storage"
)

const startupVisitCount = 8999

type startupTrace struct {
	logger.Interface
	replacements      int
	visitIndexChanges int
	indexChanges      []string
}

func (trace *startupTrace) Trace(_ context.Context, _ time.Time, render func() (string, int64), _ error) {
	text, _ := render()
	if strings.Contains(text, "__temp") {
		trace.replacements++
	}
	operation, _, _ := strings.Cut(text, " ")
	if operation == "CREATE" || operation == "DROP" {
		if strings.Contains(text, "idx_site_visits_") {
			trace.visitIndexChanges++
		}
		trace.indexChanges = append(trace.indexChanges, text)
	}
}

func TestTrafficIdentityPopulatedSchemaIsStable(testingT *testing.T) {
	filename := filepath.Join(testingT.TempDir(), "startup.sqlite")
	site := model.Site{ID: storage.NewID(), Name: testSiteNameValue, AllowedOrigin: testSiteAllowedOriginValue, CreatorEmail: testOwnerEmailValue}
	reportID, monitorID, issueID := storage.NewID(), storage.NewID(), storage.NewID()
	testingT.Run("populate", func(testingT *testing.T) {
		database := openTrafficStorage(testingT, filename)
		activity, err := storage.PrepareSchema(database)
		require.NoError(testingT, err)
		require.Positive(testingT, activity.Creates)
		for _, row := range []any{
			&site,
			&model.Feedback{ID: storage.NewID(), SiteID: site.ID, Contact: testFeedbackContactValue, Message: testFeedbackMessageValue},
			&model.User{Email: testOwnerEmailValue, Name: testSiteNameValue},
			&model.Subscriber{ID: storage.NewID(), SiteID: site.ID, Email: testSubscriberEmailValue, Status: "active"},
			&model.SiteVisitRollup{ID: storage.NewID(), SiteID: site.ID, Date: time.Now().UTC(), PageViews: 1, UniqueVisitors: 1},
			&model.SiteVisitCount{SiteID: site.ID, Date: "2026-12-31", Count: 1},
			&model.TrafficReportSchedule{ID: storage.NewID(), SiteID: site.ID, Frequency: "daily", RecipientEmail: testOwnerEmailValue, Timezone: "UTC"},
			&model.PortfolioTrafficReportDefinition{ID: reportID, UserEmail: testOwnerEmailValue, Name: testSiteNameValue},
			&model.PortfolioTrafficReportDefinitionSite{ID: storage.NewID(), ReportID: reportID, SiteID: site.ID},
			&model.PortfolioTrafficReportSchedule{ID: storage.NewID(), UserEmail: testOwnerEmailValue, ReportID: reportID, Frequency: "daily", RecipientEmail: testOwnerEmailValue, Timezone: "UTC"},
			&model.SentryIssue{ID: issueID, SiteID: site.ID, GroupingKey: "group", Title: "title", Status: "open", Level: "error", Platform: "javascript", Environment: "test"},
			&model.SentryOccurrence{ID: storage.NewID(), SiteID: site.ID, IssueID: issueID, EventID: storage.NewID(), RawMessage: "message", Platform: "javascript", Environment: "test", Level: "error", ReceivedAt: time.Now().UTC()},
			&model.SiteMobileApp{ID: storage.NewID(), SiteID: site.ID, ClientID: storage.NewID(), Platform: "ios", AppIdentifier: "org.example.test", DisplayName: testSiteNameValue},
			&model.SiteTeamMember{ID: storage.NewID(), SiteID: site.ID, Email: testSubscriberEmailValue},
			&model.SiteHealthMonitor{ID: monitorID, SiteID: site.ID, TargetURL: testSiteAllowedOriginValue, RecipientEmail: testOwnerEmailValue},
			&model.SiteHealthEvent{ID: storage.NewID(), SiteID: site.ID, MonitorID: monitorID, Kind: "check", Status: "up", TargetURL: testSiteAllowedOriginValue},
			&model.BillingCheckout{ID: storage.NewID(), UserEmail: testOwnerEmailValue, Environment: "sandbox", Plan: model.BillingPlanPro, PriceID: "pri_test", TransactionID: "txn_test"},
			&model.SiteBlockedOrigin{SiteID: "blocked-site", Collector: model.SiteCollectorWidget, Origin: "https://blocked.example", LastRejectedAt: time.Now().UTC()},
		} {
			require.NoError(testingT, database.Create(row).Error)
		}
		visits := make([]model.SiteVisit, startupVisitCount)
		for index := range visits {
			visit, err := model.NewSiteVisit(model.SiteVisitInput{SiteID: site.ID, URL: site.AllowedOrigin, VisitorID: storage.NewID()})
			require.NoError(testingT, err)
			visits[index] = visit
		}
		require.NoError(testingT, database.CreateInBatches(visits, 100).Error)
	})
	for range 3 {
		testingT.Run("reopen", func(testingT *testing.T) {
			database := openTrafficStorage(testingT, filename)
			trace := &startupTrace{Interface: logger.Discard}
			require.NoError(testingT, storage.AutoMigrate(database.Session(&gorm.Session{Logger: trace})))
			require.Zero(testingT, trace.replacements, "GORM must leave populated tables intact")
			require.Zero(testingT, trace.visitIndexChanges, "existing visit indexes must stay in place")
			require.Empty(testingT, trace.indexChanges)
			activity, err := storage.PrepareSchema(database)
			require.NoError(testingT, err)
			require.Positive(testingT, activity.Statements)
			require.Zero(testingT, activity.Alters)
			require.Zero(testingT, activity.Creates)
			require.Zero(testingT, activity.Drops)
			var count int64
			require.NoError(testingT, database.Model(&model.SiteVisit{}).Where(model.SiteVisit{SiteID: site.ID}).Count(&count).Error)
			require.EqualValues(testingT, startupVisitCount, count)
			var saved model.PortfolioTrafficReportDefinitionSite
			require.NoError(testingT, database.First(&saved, model.PortfolioTrafficReportDefinitionSite{ReportID: reportID}).Error)
			require.Equal(testingT, site.ID, saved.SiteID)
			require.True(testingT, database.Migrator().HasIndex(&model.SiteVisit{}, "idx_site_visits_site_bot_occurred"))
		})
	}
}

// A populated visit table predating the optional report fields still needs
// column additions. All later starts must leave that table alone.
type initialVisit struct {
	ID         string    `gorm:"primaryKey"`
	SiteID     string    `gorm:"not null"`
	OccurredAt time.Time `gorm:"not null"`
}

func (initialVisit) TableName() string { return "site_visits" }

func TestTrafficIdentityStartupAddsMissingVisitColumns(testingT *testing.T) {
	filename := filepath.Join(testingT.TempDir(), "initial.sqlite")
	previous := initialVisit{ID: storage.NewID(), SiteID: storage.NewID(), OccurredAt: time.Now().UTC()}
	testingT.Run("seed previous schema", func(testingT *testing.T) {
		database := openTrafficStorage(testingT, filename)
		require.NoError(testingT, database.Migrator().CreateTable(&initialVisit{}))
		require.NoError(testingT, database.Create(&previous).Error)
		require.False(testingT, database.Migrator().HasColumn(&model.SiteVisit{}, "PageTitle"))
	})
	testingT.Run("add columns", func(testingT *testing.T) {
		database := openTrafficStorage(testingT, filename)
		activity, err := storage.PrepareSchema(database)
		require.NoError(testingT, err)
		require.Positive(testingT, activity.Alters)
		require.True(testingT, database.Migrator().HasColumn(&model.SiteVisit{}, "PageTitle"))
	})
	database := openTrafficStorage(testingT, filename)
	activity, err := storage.PrepareSchema(database)
	require.NoError(testingT, err)
	require.Positive(testingT, activity.Statements)
	require.Zero(testingT, activity.Alters)
	require.Zero(testingT, activity.Creates)
	require.Zero(testingT, activity.Drops)
	var visit model.SiteVisit
	require.NoError(testingT, database.First(&visit, model.SiteVisit{ID: previous.ID}).Error)
	require.Equal(testingT, previous.SiteID, visit.SiteID)
	require.True(testingT, previous.OccurredAt.Equal(visit.OccurredAt))

	// Prove that an actual index repair is visible even though the final
	// index inventory is identical before and after the repair.
	trace := &startupTrace{Interface: logger.Discard}
	observed := database.Session(&gorm.Session{Logger: trace})
	require.NoError(testingT, observed.Migrator().DropIndex(&model.SiteVisit{}, "idx_site_visits_site_bot_occurred"))
	require.NoError(testingT, storage.AutoMigrate(observed))
	require.Equal(testingT, 2, trace.visitIndexChanges)
	require.True(testingT, database.Migrator().HasIndex(&model.SiteVisit{}, "idx_site_visits_site_bot_occurred"))
}
