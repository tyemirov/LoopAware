package storage

import (
	"bytes"
	"log"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
)

func TestTrafficIdentitySchemaObservationStaysPrivate(testingT *testing.T) {
	database, err := OpenDatabase(Config{DriverName: DriverNameSQLite, DataSourceName: ":memory:"})
	require.NoError(testingT, err)
	pool, err := database.DB()
	require.NoError(testingT, err)
	testingT.Cleanup(func() { require.NoError(testingT, pool.Close()) })

	var output bytes.Buffer
	var activity SchemaActivity
	observer := schemaObserver{Interface: logger.New(log.New(&output, "", 0), logger.Config{LogLevel: logger.Warn}), activity: &activity}
	observed := database.Session(&gorm.Session{Logger: observer}).Debug()
	require.NoError(testingT, observed.Migrator().CreateTable(&model.User{}))
	user := model.User{Email: "private@example.org", Name: "private name"}
	require.NoError(testingT, observed.Create(&user).Error)
	require.NoError(testingT, observed.Migrator().DropTable(&model.User{}))
	require.Positive(testingT, activity.Creates)
	require.Positive(testingT, activity.Drops)
	require.NotEmpty(testingT, output.String())
	require.NotContains(testingT, output.String(), user.Name)
	require.NotContains(testingT, output.String(), user.Email)
	require.NotContains(testingT, output.String(), "users")
	filter, ok := observed.Logger.(gorm.ParamsFilter)
	require.True(testingT, ok)
	statement := observed.Session(&gorm.Session{DryRun: true}).Create(&user).Statement
	require.NotEmpty(testingT, statement.Vars)
	_, values := filter.ParamsFilter(testingT.Context(), statement.SQL.String(), statement.Vars...)
	require.Empty(testingT, values)
}

func TestTrafficIdentitySchemaFailureIncludesSubject(testingT *testing.T) {
	database, err := OpenDatabase(Config{DriverName: DriverNameSQLite, DataSourceName: ":memory:"})
	require.NoError(testingT, err)
	pool, err := database.DB()
	require.NoError(testingT, err)
	testingT.Cleanup(func() { require.NoError(testingT, pool.Close()) })
	var output bytes.Buffer
	var activity SchemaActivity
	observer := schemaObserver{Interface: logger.New(log.New(&output, "", 0), logger.Config{LogLevel: logger.Warn}), activity: &activity}
	observed := database.Session(&gorm.Session{Logger: observer})
	user := model.User{Email: "sensitive@example.org", Name: "sensitive subject"}
	require.Error(testingT, observed.Create(&user).Error)
	require.Contains(testingT, output.String(), "`users`")
	require.NotContains(testingT, output.String(), user.Name)
	require.NotContains(testingT, output.String(), user.Email)
}
