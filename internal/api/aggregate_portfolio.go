package api

import (
	"context"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
)

type portfolioSiteCounts struct {
	start        time.Time
	hasAggregate bool
	detailedIDs  []string
	dailyCounts  []model.SiteVisitCount
	sites        []PortfolioTrafficSiteRecord
}

// Load each profile from its own model, using the same start for totals and trends.
func loadPortfolioSiteCounts(ctx context.Context, database *gorm.DB, sites []model.Site, days int) (portfolioSiteCounts, error) {
	var counts portfolioSiteCounts
	var aggregateIDs []string
	for _, site := range sites {
		if site.TrafficProfile == model.TrafficProfileAggregate {
			aggregateIDs = append(aggregateIDs, site.ID)
		} else {
			counts.detailedIDs = append(counts.detailedIDs, site.ID)
		}
	}

	counts.hasAggregate = len(aggregateIDs) > 0
	if counts.hasAggregate {
		counts.start = aggregateCalendarStart(days)
		if err := database.WithContext(ctx).
			Where(map[string]any{"site_id": aggregateIDs}).
			Where(clause.Gte{Column: "date", Value: counts.start.Format(visitTrendDateFormat)}).
			Find(&counts.dailyCounts).Error; err != nil {
			return portfolioSiteCounts{}, err
		}
	} else {
		counts.start = visitWindowStartTime(days)
	}
	groups, err := groupedVisitCounts(ctx, database, counts.detailedIDs, counts.start, false)
	if err != nil {
		return portfolioSiteCounts{}, err
	}
	bySite := make(map[string]visitGroup, len(sites))
	for _, group := range groups {
		bySite[group.SiteID] = group
	}
	for _, daily := range counts.dailyCounts {
		total := bySite[daily.SiteID]
		total.PageViews += daily.Count
		bySite[daily.SiteID] = total
	}
	for _, site := range sites {
		total := bySite[site.ID]
		counts.sites = append(counts.sites, PortfolioTrafficSiteRecord{
			SiteID:             site.ID,
			SiteName:           strings.TrimSpace(site.Name),
			VisitCount:         total.PageViews,
			UniqueVisitorCount: total.UniqueVisitors,
			CountsOnly:         site.TrafficProfile == model.TrafficProfileAggregate,
		})
	}
	sort.Slice(counts.sites, func(leftIndex, rightIndex int) bool {
		left, right := counts.sites[leftIndex], counts.sites[rightIndex]
		if left.VisitCount != right.VisitCount {
			return left.VisitCount > right.VisitCount
		}
		if counts.hasAggregate {
			return left.SiteName < right.SiteName
		}
		return strings.ToLower(left.SiteName) < strings.ToLower(right.SiteName)
	})
	return counts, nil
}

func (counts portfolioSiteCounts) trend(groups []visitGroup, days int) []VisitTrendPoint {
	byDay := make(map[string]VisitTrendPoint, days)
	for _, group := range groups {
		point := byDay[group.Day]
		point.PageViews += group.PageViews
		point.UniqueVisitors += group.UniqueVisitors
		byDay[group.Day] = point
	}
	for _, daily := range counts.dailyCounts {
		point := byDay[daily.Date]
		point.PageViews += daily.Count
		byDay[daily.Date] = point
	}

	// A detailed-only one-day window can span two UTC dates. Each other
	// window contains a fixed number of calendar days, including empty days.
	dates := make([]string, 0, days)
	if days == 1 && !counts.hasAggregate {
		for day := range byDay {
			dates = append(dates, day)
		}
		sort.Strings(dates)
	} else {
		for index := range days {
			dates = append(dates, counts.start.AddDate(0, 0, index).Format(visitTrendDateFormat))
		}
	}
	trend := make([]VisitTrendPoint, 0, len(dates))
	for _, date := range dates {
		point := byDay[date]
		point.Date = date
		trend = append(trend, point)
	}
	return trend
}
