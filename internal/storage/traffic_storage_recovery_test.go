package storage_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
	"github.com/MarkoPoloResearchLab/loopaware/internal/storage"
)

func openTrafficStorage(testingT *testing.T, dataSourceName string) *gorm.DB {
	testingT.Helper()
	database, err := storage.OpenDatabase(storage.Config{DriverName: storage.DriverNameSQLite, DataSourceName: dataSourceName})
	require.NoError(testingT, err)
	pool, err := database.DB()
	require.NoError(testingT, err)
	testingT.Cleanup(func() { require.NoError(testingT, pool.Close()) })
	return database
}

func TestTrafficIdentityFailedCommitReleasesFile(testingT *testing.T) {
	dataSourceName := "file:" + filepath.Join(testingT.TempDir(), "traffic.sqlite") + "?_foreign_keys=on"
	writer := openTrafficStorage(testingT, dataSourceName)
	require.NoError(testingT, storage.AutoMigrate(writer))
	site := model.Site{ID: storage.NewID(), Name: testSiteNameValue, AllowedOrigin: testSiteAllowedOriginValue}
	require.NoError(testingT, writer.Create(&site).Error)
	reader := openTrafficStorage(testingT, dataSourceName)

	// The independent read transaction lets the update run but prevents its commit.
	var before model.Site
	var update *gorm.DB
	require.NoError(testingT, reader.Transaction(func(transaction *gorm.DB) error {
		if err := transaction.First(&before, model.Site{ID: site.ID}).Error; err != nil {
			return err
		}
		update = writer.Model(&model.Site{ID: site.ID}).Updates(model.Site{FaviconOrigin: site.AllowedOrigin})
		return nil
	}))
	require.EqualValues(testingT, 1, update.RowsAffected)
	require.ErrorContains(testingT, update.Error, "SQLITE_BUSY")

	visit, err := model.NewSiteVisit(model.SiteVisitInput{SiteID: site.ID, URL: site.AllowedOrigin})
	require.NoError(testingT, err)
	require.NoError(testingT, writer.Create(&visit).Error, "the original writer must accept the next transaction")
	var after model.Site
	require.NoError(testingT, reader.First(&after, model.Site{ID: site.ID}).Error)
	require.Equal(testingT, before.FaviconOrigin, after.FaviconOrigin, "a failed commit must not persist the update")
	var saved model.SiteVisit
	require.NoError(testingT, reader.First(&saved, model.SiteVisit{ID: visit.ID}).Error)
	require.Equal(testingT, site.ID, saved.SiteID)
}

func TestTrafficIdentityStoragePoolAndLogs(testingT *testing.T) {
	database := openTrafficStorage(testingT, ":memory:")
	pool, err := database.DB()
	require.NoError(testingT, err)
	require.Equal(testingT, 1, pool.Stats().MaxOpenConnections)
	filter, ok := database.Logger.(gorm.ParamsFilter)
	require.True(testingT, ok)
	statement := database.Session(&gorm.Session{DryRun: true}).First(&model.Site{}, model.Site{OwnerEmail: testOwnerEmailValue}).Statement
	require.NotEmpty(testingT, statement.Vars)
	query, values := filter.ParamsFilter(testingT.Context(), statement.SQL.String(), statement.Vars...)
	require.NotEmpty(testingT, query)
	require.NotContains(testingT, query, testOwnerEmailValue)
	require.Empty(testingT, values)
}

func TestTrafficIdentityStorageRejectsConflictingTimeFormats(testingT *testing.T) {
	for _, query := range []string{
		"_time_format=datetime",
		"_time_format=sqlite&_time_format=datetime",
		"_time_integer_format=unix",
		"_time_format=sqlite&_time_integer_format=unix_nano",
		"_timezone=America%2FLos_Angeles",
		"_timezone=UTC&_timezone=Local",
		"_foreign_keys=%GG",
	} {
		testingT.Run(query, func(testingT *testing.T) {
			_, err := storage.OpenDatabase(storage.Config{DriverName: storage.DriverNameSQLite, DataSourceName: ":memory:?" + query})
			require.Error(testingT, err)
		})
	}
}

func TestTrafficIdentityStoragePreservesQueryAndTimestamps(testingT *testing.T) {
	filename := filepath.Join(testingT.TempDir(), "traffic records.sqlite")
	midnight := time.Date(2026, time.December, 31, 0, 0, 0, 0, time.UTC)
	site := model.Site{ID: storage.NewID(), Name: testSiteNameValue, AllowedOrigin: testSiteAllowedOriginValue, CreatorEmail: testExistingCreatorEmail}
	testingT.Run("create populated file", func(testingT *testing.T) {
		writer := openTrafficStorage(testingT, filename)
		require.NoError(testingT, storage.AutoMigrate(writer))
		require.NoError(testingT, writer.Create(&site).Error)
		for _, occurred := range []time.Time{midnight.Add(-time.Nanosecond), midnight, midnight.Add(time.Nanosecond)} {
			visit, err := model.NewSiteVisit(model.SiteVisitInput{SiteID: site.ID, URL: site.AllowedOrigin, Occurred: occurred})
			require.NoError(testingT, err)
			require.NoError(testingT, writer.Create(&visit).Error)
		}
	})
	testingT.Run("prepare populated file", func(testingT *testing.T) {
		reopened := openTrafficStorage(testingT, "file:"+filename+"?_foreign_keys=on&_time_format=sqlite&_timezone=UTC")
		require.NoError(testingT, storage.AutoMigrate(reopened))
		var stored model.Site
		require.NoError(testingT, reopened.First(&stored, model.Site{ID: site.ID}).Error)
		require.Equal(testingT, site.CreatorEmail, stored.CreatorEmail)
		require.Equal(testingT, model.TrafficProfileDetailed, stored.TrafficProfile)
	})
	reader := openTrafficStorage(testingT, "file:"+filename+"?mode=ro&_foreign_keys=on")
	var visits []model.SiteVisit
	require.NoError(testingT, reader.Where(model.SiteVisit{SiteID: site.ID}).
		Order(clause.OrderByColumn{Column: clause.Column{Name: "occurred_at"}}).Find(&visits).Error)
	require.Len(testingT, visits, 3)
	for index, visit := range visits {
		require.Equal(testingT, midnight.Add(time.Duration(index-1)*time.Nanosecond), visit.OccurredAt)
	}
	var count int64
	require.NoError(testingT, reader.Model(&model.SiteVisit{}).Where(clause.Gte{Column: "occurred_at", Value: midnight}).Count(&count).Error)
	require.EqualValues(testingT, 2, count)
	require.ErrorContains(testingT, reader.Model(&site).Updates(model.Site{Name: "Read-only file"}).Error, "readonly")
}
