package storage

import (
	"errors"
	"fmt"
	"slices"

	"github.com/go-gormigrate/gormigrate/v2"
	"gorm.io/gorm"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
)

const (
	portfolioEmailIndex         = "idx_portfolio_traffic_report_schedules_user_email"
	portfolioSingularEmailIndex = "idx_portfolio_traffic_report_schedule_user_email"
	portfolioUserReportIndex    = "idx_portfolio_report_schedule_user_report"
)

func migratePortfolioIndexes(database *gorm.DB) error {
	options := gormigrate.Options{TableName: "schema_migrations", UseTransaction: true}
	migrations := []*gormigrate.Migration{{
		ID:      "retire-portfolio-email-uniqueness",
		Migrate: retirePortfolioEmailUniqueness,
	}}
	if err := gormigrate.New(database, &options, migrations).Migrate(); err != nil {
		return fmt.Errorf("migrate portfolio schedule indexes: %w", err)
	}
	return nil
}

// AutoMigrate establishes per-report uniqueness before this step. The current
// lookup shares its name with an older unique index, so inspect its definition.
func retirePortfolioEmailUniqueness(transaction *gorm.DB) error {
	migrator := transaction.Migrator()
	schedule := &model.PortfolioTrafficReportSchedule{}
	indexes, err := migrator.GetIndexes(schedule)
	if err != nil {
		return fmt.Errorf("inspect portfolio schedule indexes: %w", err)
	}
	var hasReportKey, hasLookup bool
	var obsolete []string
	for _, index := range indexes {
		unique, known := index.Unique()
		switch index.Name() {
		case portfolioUserReportIndex:
			hasReportKey = known && unique && slices.Equal(index.Columns(), []string{"user_email", "report_id"})
		case portfolioEmailIndex, portfolioSingularEmailIndex:
			if !known || !slices.Equal(index.Columns(), []string{"user_email"}) {
				return fmt.Errorf("unexpected portfolio schedule index definition for %s", index.Name())
			}
			if unique {
				obsolete = append(obsolete, index.Name())
			} else if index.Name() == portfolioEmailIndex {
				hasLookup = true
			}
		}
	}
	if !hasReportKey {
		return errors.New("portfolio schedule requires unique user and report pairs")
	}
	for _, name := range obsolete {
		if err := migrator.DropIndex(schedule, name); err != nil {
			return fmt.Errorf("drop obsolete portfolio index %s: %w", name, err)
		}
	}
	if !hasLookup {
		if err := migrator.CreateIndex(schedule, portfolioEmailIndex); err != nil {
			return fmt.Errorf("create portfolio schedule email lookup: %w", err)
		}
	}
	return nil
}
