package api

import (
	"context"
	"time"

	"gorm.io/gen/field"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
)

type visitGroup struct {
	SiteID           string
	Day              string
	PageViews        int64
	UniqueVisitors   int64
	ShortestIDLength *int
}

// Keep visitors distinct within a site. Grouping by date also makes the same
// visitor count once on each day that they visited.
func groupedVisitCounts(ctx context.Context, database *gorm.DB, siteIDs []string, startTime time.Time, daily bool) ([]visitGroup, error) {
	if len(siteIDs) == 0 {
		return nil, nil
	}
	site := field.NewString("", "site_id")
	visitor := field.NewString("", "visitor_id")
	occurred := field.NewTime("", "occurred_at")
	query := database.WithContext(ctx).Model(&model.SiteVisit{}).Where(site.In(siteIDs...)).Where(map[string]any{"is_bot": false}).Group("site_id")
	if !startTime.IsZero() {
		query = query.Where(occurred.Gte(startTime))
	}
	columns := []clause.Expression{site, field.ALL.Count().As("page_views"), visitor.Distinct().Count().As("unique_visitors"), visitor.Length().Min().As("shortest_id_length")}
	if daily {
		columns = append(columns, occurred.Date().As("day"))
		query = query.Group("day").Order(clause.OrderByColumn{Column: clause.Column{Name: "day"}})
	}
	var rows []visitGroup
	if err := query.Clauses(clause.Select{Expression: clause.CommaExpression{Exprs: columns}}).Find(&rows).Error; err != nil {
		return nil, trafficStorageError(err)
	}
	// Distinct counts include one empty string if any anonymous visit was recorded.
	// Keep those page views while excluding the empty identifier from the audience.
	for i := range rows {
		if rows[i].ShortestIDLength != nil && *rows[i].ShortestIDLength == 0 {
			rows[i].UniqueVisitors--
		}
	}
	return rows, nil
}
