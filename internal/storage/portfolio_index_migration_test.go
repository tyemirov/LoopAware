package storage_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
	"github.com/MarkoPoloResearchLab/loopaware/internal/storage"
)

const (
	scheduleEmailIndex  = "idx_portfolio_traffic_report_schedules_user_email"
	singularEmailIndex  = "idx_portfolio_traffic_report_schedule_user_email"
	reportScheduleIndex = "idx_portfolio_report_schedule_user_report"
	migrationHistory    = "schema_migrations"
	scheduleMigration   = "retire-portfolio-email-uniqueness"
)

// Both names occurred before users could schedule more than one report.
type singleReportIndexes struct {
	UserEmail string `gorm:"uniqueIndex:idx_portfolio_traffic_report_schedules_user_email;uniqueIndex:idx_portfolio_traffic_report_schedule_user_email"`
}

func (singleReportIndexes) TableName() string { return "portfolio_traffic_report_schedules" }

func seedSchedule(testingT *testing.T, database *gorm.DB, previousIndex string) model.PortfolioTrafficReportSchedule {
	testingT.Helper()
	schedule := model.PortfolioTrafficReportSchedule{ID: storage.NewID(), UserEmail: testOwnerEmailValue, ReportID: storage.NewID(), RecipientEmail: testOwnerEmailValue, Frequency: "weekly", Timezone: "UTC", Enabled: true}
	migrator := database.Migrator()
	require.NoError(testingT, migrator.CreateTable(&schedule))
	if previousIndex != "" {
		require.NoError(testingT, migrator.DropIndex(&schedule, scheduleEmailIndex))
		require.NoError(testingT, migrator.DropIndex(&schedule, reportScheduleIndex))
		require.NoError(testingT, migrator.CreateIndex(&singleReportIndexes{}, previousIndex))
	}
	require.NoError(testingT, database.Create(&schedule).Error)
	return schedule
}

func requireScheduleIndex(testingT *testing.T, database *gorm.DB, name string, unique bool, columns ...string) {
	testingT.Helper()
	indexes, err := database.Migrator().GetIndexes(&model.PortfolioTrafficReportSchedule{})
	require.NoError(testingT, err)
	for _, index := range indexes {
		if index.Name() != name {
			continue
		}
		actual, known := index.Unique()
		require.True(testingT, known)
		require.Equal(testingT, unique, actual)
		require.Equal(testingT, columns, index.Columns())
		return
	}
	testingT.Fatalf("missing index %s", name)
}

func requireScheduleHistory(testingT *testing.T, database *gorm.DB) {
	testingT.Helper()
	var count int64
	require.NoError(testingT, database.Table(migrationHistory).Where(map[string]any{"id": scheduleMigration}).Count(&count).Error)
	require.EqualValues(testingT, 1, count)
}

func TestTrafficIdentityPortfolioIndexMigration(testingT *testing.T) {
	for _, previous := range []string{"", scheduleEmailIndex, singularEmailIndex} {
		testingT.Run("from_"+previous, func(testingT *testing.T) {
			filename := filepath.Join(testingT.TempDir(), "schedules.sqlite")
			var original model.PortfolioTrafficReportSchedule
			testingT.Run("populate", func(testingT *testing.T) {
				database := openTrafficStorage(testingT, filename)
				original = seedSchedule(testingT, database, previous)
			})
			testingT.Run("migrate", func(testingT *testing.T) {
				database := openTrafficStorage(testingT, filename)
				activity, err := storage.PrepareSchema(database)
				require.NoError(testingT, err)
				if previous == "" {
					require.Zero(testingT, activity.Drops)
				} else {
					require.Equal(testingT, 1, activity.Drops)
				}
				requireScheduleHistory(testingT, database)
				requireScheduleIndex(testingT, database, scheduleEmailIndex, false, "user_email")
				requireScheduleIndex(testingT, database, reportScheduleIndex, true, "user_email", "report_id")
				require.False(testingT, database.Migrator().HasIndex(&original, singularEmailIndex))
				var saved model.PortfolioTrafficReportSchedule
				require.NoError(testingT, database.First(&saved, model.PortfolioTrafficReportSchedule{ID: original.ID}).Error)
				require.Equal(testingT, original.ReportID, saved.ReportID)
				require.Equal(testingT, original.UserEmail, saved.UserEmail)
				require.True(testingT, saved.Enabled)
				second := original
				second.ID, second.ReportID = storage.NewID(), storage.NewID()
				require.NoError(testingT, database.Create(&second).Error)
				second.ID = storage.NewID()
				require.ErrorContains(testingT, database.Create(&second).Error, "UNIQUE constraint failed")
			})
			testingT.Run("repeat", func(testingT *testing.T) {
				database := openTrafficStorage(testingT, filename)
				activity, err := storage.PrepareSchema(database)
				require.NoError(testingT, err)
				require.Positive(testingT, activity.Statements)
				require.Zero(testingT, activity.Creates)
				require.Zero(testingT, activity.Drops)
				require.Zero(testingT, activity.Alters)
				requireScheduleHistory(testingT, database)
				var count int64
				require.NoError(testingT, database.Model(&model.PortfolioTrafficReportSchedule{}).Where(model.PortfolioTrafficReportSchedule{UserEmail: original.UserEmail}).Count(&count).Error)
				require.EqualValues(testingT, 2, count)
			})
		})
	}
}

func TestTrafficIdentityPortfolioIndexMigrationRetriesAfterRollback(testingT *testing.T) {
	filename := filepath.Join(testingT.TempDir(), "rollback.sqlite")
	testingT.Run("interrupt marker write", func(testingT *testing.T) {
		database := openTrafficStorage(testingT, filename)
		seedSchedule(testingT, database, scheduleEmailIndex)
		fail := errors.New("injected migration recording failure")
		require.NoError(testingT, database.Callback().Create().After("gorm:create").Register("test:interrupt_schedule_migration", func(transaction *gorm.DB) {
			if transaction.Statement.Table == migrationHistory {
				transaction.AddError(fail)
			}
		}))
		require.ErrorIs(testingT, storage.AutoMigrate(database), fail)
		require.False(testingT, database.Migrator().HasTable(migrationHistory))
		requireScheduleIndex(testingT, database, scheduleEmailIndex, true, "user_email")
		requireScheduleIndex(testingT, database, reportScheduleIndex, true, "user_email", "report_id")
	})
	database := openTrafficStorage(testingT, filename)
	require.NoError(testingT, storage.AutoMigrate(database))
	requireScheduleIndex(testingT, database, scheduleEmailIndex, false, "user_email")
	requireScheduleHistory(testingT, database)
}

type previousSchedule struct {
	ID             string `gorm:"primaryKey"`
	UserEmail      string `gorm:"not null;uniqueIndex:idx_portfolio_traffic_report_schedules_user_email"`
	Enabled        bool   `gorm:"not null;default:false;index"`
	Frequency      string `gorm:"not null"`
	RecipientEmail string `gorm:"not null"`
	Timezone       string `gorm:"not null"`
	SendHour       int    `gorm:"not null"`
	SendMinute     int    `gorm:"not null"`
	Weekday        int    `gorm:"not null"`
	MonthDay       int    `gorm:"not null"`
}

func (previousSchedule) TableName() string { return "portfolio_traffic_report_schedules" }

func TestTrafficIdentityPortfolioBeforeReportIDs(testingT *testing.T) {
	filename := filepath.Join(testingT.TempDir(), "previous.sqlite")
	original := previousSchedule{ID: storage.NewID(), UserEmail: testOwnerEmailValue, Enabled: true, Frequency: "weekly", RecipientEmail: testOwnerEmailValue, Timezone: "UTC", SendHour: 10}
	testingT.Run("previous layout", func(testingT *testing.T) {
		database := openTrafficStorage(testingT, filename)
		require.NoError(testingT, database.Migrator().CreateTable(&original))
		require.NoError(testingT, database.Create(&original).Error)
	})
	database := openTrafficStorage(testingT, filename)
	require.NoError(testingT, storage.AutoMigrate(database))
	var saved model.PortfolioTrafficReportSchedule
	require.NoError(testingT, database.First(&saved, model.PortfolioTrafficReportSchedule{ID: original.ID}).Error)
	require.Equal(testingT, model.PortfolioTrafficReportDefaultID, saved.ReportID)
	require.Equal(testingT, original.SendHour, saved.SendHour)
	require.True(testingT, saved.Enabled)
	requireScheduleIndex(testingT, database, scheduleEmailIndex, false, "user_email")
	requireScheduleIndex(testingT, database, reportScheduleIndex, true, "user_email", "report_id")
	requireScheduleHistory(testingT, database)
}

type invalidScheduleIndexes struct {
	RecipientEmail string `gorm:"index:idx_portfolio_report_schedule_user_report;uniqueIndex:idx_portfolio_traffic_report_schedule_user_email"`
}

func (invalidScheduleIndexes) TableName() string { return "portfolio_traffic_report_schedules" }

func TestTrafficIdentityPortfolioRejectsUnexpectedIndexes(testingT *testing.T) {
	for _, index := range []string{reportScheduleIndex, singularEmailIndex} {
		testingT.Run(index, func(testingT *testing.T) {
			database := openTrafficStorage(testingT, filepath.Join(testingT.TempDir(), "drift.sqlite"))
			seedSchedule(testingT, database, scheduleEmailIndex)
			require.NoError(testingT, database.Migrator().CreateIndex(&invalidScheduleIndexes{}, index))
			require.ErrorContains(testingT, storage.AutoMigrate(database), "migrate portfolio schedule indexes")
			require.False(testingT, database.Migrator().HasTable(migrationHistory))
			requireScheduleIndex(testingT, database, scheduleEmailIndex, true, "user_email")
		})
	}
}
