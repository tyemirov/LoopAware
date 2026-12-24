package api

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm/clause"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
)

const (
	visitURLColumn        = "url"
	visitPathColumn       = "path"
	visitSiteIDColumn     = "site_id"
	visitBotColumn        = "is_bot"
	visitOccurredAtColumn = "occurred_at"
)

// topPageEntries adds the address of the latest matching visit to each ranked page.
func (handlers *SiteHandlers) topPageEntries(ctx context.Context, site model.Site, pages []TopPageStat, startTime time.Time) ([]TopPageEntry, error) {
	allowedOrigins := mergedAllowedOrigins(site.AllowedOrigin, site.TrafficAllowedOrigins)
	entries := make([]TopPageEntry, 0, len(pages))
	for _, page := range pages {
		address, err := handlers.pageAddress(ctx, site.ID, allowedOrigins, page.Path, startTime)
		if err != nil {
			return nil, fmt.Errorf("top page address for site %s: %w", site.ID, err)
		}
		entries = append(entries, TopPageEntry{
			Path:               page.Path,
			URL:                address,
			VisitCount:         page.VisitCount,
			UniqueVisitorCount: page.UniqueVisitorCount,
		})
	}
	return entries, nil
}

// pageAddress returns nil when no visit recorded a complete address at an allowed website origin.
func (handlers *SiteHandlers) pageAddress(ctx context.Context, siteID string, allowedOrigins string, path string, startTime time.Time) (*string, error) {
	urlColumn := clause.Column{Name: visitURLColumn}
	var originMatches []clause.Expression
	for _, allowedOrigin := range parseAllowedOrigins(allowedOrigins) {
		origin := normalizeOriginValue(allowedOrigin)
		if strings.HasPrefix(origin, "http://") || strings.HasPrefix(origin, "https://") {
			originMatches = append(originMatches, clause.Like{Column: urlColumn, Value: origin + "/%"})
		}
	}
	if len(originMatches) == 0 {
		return nil, nil
	}

	occurredColumn := clause.Column{Name: visitOccurredAtColumn}
	query := handlers.database.WithContext(ctx).
		Where(clause.Eq{Column: clause.Column{Name: visitSiteIDColumn}, Value: siteID}).
		Where(clause.Eq{Column: clause.Column{Name: visitBotColumn}, Value: false}).
		// Ranked paths omit the trailing slash that a visit can have.
		Where(clause.IN{Column: clause.Column{Name: visitPathColumn}, Values: []any{path, path + "/"}}).
		Where(clause.Or(originMatches...))
	if !startTime.IsZero() {
		query = query.Where(clause.Gte{Column: occurredColumn, Value: startTime})
	}
	var visits []model.SiteVisit
	err := query.
		Order(clause.OrderBy{Columns: []clause.OrderByColumn{
			{Column: occurredColumn, Desc: true},
			{Column: clause.PrimaryColumn, Desc: true},
		}}).
		Limit(1).
		Find(&visits).Error
	if err != nil || len(visits) == 0 {
		return nil, err
	}
	address, complete := visits[0].PageAddress()
	// Visitors supply the URL, and "_" in a host name is a wildcard in the pattern match.
	if !complete || !isOriginAllowed(allowedOrigins, "", "", address) {
		return nil, nil
	}
	return &address, nil
}
