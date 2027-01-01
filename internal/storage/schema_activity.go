package storage

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// SchemaActivity counts operations observed during a single successful startup.
// The counts describe statements, not the number of objects affected.
type SchemaActivity struct {
	Statements int
	Creates    int
	Alters     int
	Drops      int
}

// PrepareSchema runs the normal migrations with a session-local observer.
// The request pool keeps its own logger when startup finishes.
func PrepareSchema(database *gorm.DB) (SchemaActivity, error) {
	var activity SchemaActivity
	observer := schemaObserver{Interface: database.Logger, activity: &activity}
	err := AutoMigrate(database.Session(&gorm.Session{Logger: observer}))
	return activity, err
}

type schemaObserver struct {
	logger.Interface
	activity *SchemaActivity
}

// GORM may change the log level during index discovery.
func (observer schemaObserver) LogMode(level logger.LogLevel) logger.Interface {
	observer.Interface = observer.Interface.LogMode(level)
	return observer
}

func (observer schemaObserver) ParamsFilter(_ context.Context, statement string, _ ...any) (string, []any) {
	return statement, nil
}

func (observer schemaObserver) Trace(ctx context.Context, started time.Time, render func() (string, int64), err error) {
	statement, rows := render()
	observer.activity.Statements++
	// Classify GORM's generated operation without retaining statements or values.
	operation, _, _ := strings.Cut(strings.TrimSpace(statement), " ")
	switch strings.ToUpper(operation) {
	case "CREATE":
		observer.activity.Creates++
	case "ALTER":
		observer.activity.Alters++
	case "DROP":
		observer.activity.Drops++
	}
	// Keep object names in parameterized slow and error diagnostics. Ordinary
	// debug output from index discovery only needs the operation name.
	if err != nil || time.Since(started) > slowQueryThreshold {
		observer.Interface.Trace(ctx, started, func() (string, int64) { return statement, rows }, err)
		return
	}
	observer.Interface.Trace(ctx, started, func() (string, int64) { return operation, rows }, err)
}
