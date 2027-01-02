package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
)

const (
	// blockedOriginLimit bounds the stored origins of one site, because any
	// client can send an arbitrary Origin header.
	blockedOriginLimit           = 20
	blockedOriginMaxLength       = 255
	blockedOriginRefreshInterval = 5 * time.Minute
	blockedOriginWindow          = 30 * 24 * time.Hour
	// installEventScanLimit bounds the search for an event from an allowed origin.
	installEventScanLimit = 20
)

type installStatusResponse struct {
	SiteID         string                  `json:"site_id"`
	Collectors     []collectorStatusRecord `json:"collectors"`
	BlockedOrigins []blockedOriginRecord   `json:"blocked_origins"`
}

// collectorStatusRecord has no time before the first accepted event. Daily
// counts store only a UTC date, so they report LastAcceptedDate.
type collectorStatusRecord struct {
	Collector        model.SiteCollector `json:"collector"`
	LastAcceptedAt   int64               `json:"last_accepted_at,omitempty"`
	LastAcceptedDate string              `json:"last_accepted_date,omitempty"`
	Origin           string              `json:"origin,omitempty"`
}

type blockedOriginRecord struct {
	Origin         string                `json:"origin"`
	Collectors     []model.SiteCollector `json:"collectors"`
	LastRejectedAt int64                 `json:"last_rejected_at"`
}

// acceptedEvent is a stored event with the address that sent it.
type acceptedEvent struct {
	receivedAt time.Time
	address    string
}

// recordBlockedOrigin remembers an origin that a collector rejected, for the
// install status of the site. A storage failure does not change the response.
func recordBlockedOrigin(context *gin.Context, database *gorm.DB, logger *zap.Logger, siteID string, collector model.SiteCollector, addresses ...string) {
	origin := ""
	for _, address := range addresses {
		if origin = normalizeOriginValue(address); origin != "" {
			break
		}
	}
	if origin == "" || len(origin) > blockedOriginMaxLength {
		return
	}
	now := time.Now().UTC()
	blocked := model.SiteBlockedOrigin{SiteID: siteID, Collector: collector, Origin: origin, LastRejectedAt: now}
	err := database.WithContext(context.Request.Context()).Transaction(func(transaction *gorm.DB) error {
		var stored []model.SiteBlockedOrigin
		if err := transaction.Where(map[string]any{"site_id": siteID}).Order("last_rejected_at desc").Find(&stored).Error; err != nil {
			return err
		}
		known := false
		for _, existing := range stored {
			if existing.Collector != collector || existing.Origin != origin {
				continue
			}
			if now.Sub(existing.LastRejectedAt) < blockedOriginRefreshInterval {
				return nil
			}
			known = true
		}
		if !known && len(stored) >= blockedOriginLimit {
			for _, expired := range stored[blockedOriginLimit-1:] {
				if err := transaction.Delete(&expired).Error; err != nil {
					return err
				}
			}
		}
		return transaction.Clauses(clause.OnConflict{UpdateAll: true}).Create(&blocked).Error
	})
	if err != nil && logger != nil {
		logger.Warn("record_blocked_origin_failed", zap.String("site_id", siteID), zap.Error(err))
	}
}

// InstallStatus reports the last accepted event of each collector and the
// origins that were recently rejected.
func (handlers *SiteHandlers) InstallStatus(context *gin.Context) {
	site, _, ok := handlers.resolveAuthorizedSite(context)
	if !ok {
		return
	}
	response, err := buildInstallStatus(handlers.database.WithContext(context.Request.Context()), site)
	if err != nil {
		handlers.logger.Warn("install_status_failed", zap.String("site_id", site.ID), zap.Error(err))
		context.JSON(http.StatusInternalServerError, gin.H{jsonKeyError: errorValueQueryFailed})
		return
	}
	context.JSON(http.StatusOK, response)
}

func buildInstallStatus(database *gorm.DB, site model.Site) (installStatusResponse, error) {
	siteRecords := database.Where(map[string]any{"site_id": site.ID}).Limit(installEventScanLimit).Session(&gorm.Session{})
	var feedback []model.Feedback
	var subscribers []model.Subscriber
	var occurrences []model.SentryOccurrence
	var blocked []model.SiteBlockedOrigin
	// Dashboard tests and mobile apps save feedback without a page address.
	err := errors.Join(
		siteRecords.Select("source_url", "created_at").Where(map[string]any{"source_kind": model.FeedbackSourceWebWidget}).Not(map[string]any{"source_url": ""}).Order("created_at desc").Find(&feedback).Error,
		siteRecords.Select("source_url", "created_at").Order("created_at desc").Find(&subscribers).Error,
		siteRecords.Select("request", "received_at").Order("received_at desc").Find(&occurrences).Error,
		database.Where(map[string]any{"site_id": site.ID}).Order("last_rejected_at desc").Find(&blocked).Error,
	)
	if err != nil {
		return installStatusResponse{}, err
	}

	feedbackEvents := make([]acceptedEvent, 0, len(feedback))
	for _, entry := range feedback {
		feedbackEvents = append(feedbackEvents, acceptedEvent{receivedAt: entry.CreatedAt, address: entry.SourceURL})
	}
	subscriberEvents := make([]acceptedEvent, 0, len(subscribers))
	for _, subscriber := range subscribers {
		subscriberEvents = append(subscriberEvents, acceptedEvent{receivedAt: subscriber.CreatedAt, address: subscriber.SourceURL})
	}
	sentryStatus := collectorStatusRecord{Collector: model.SiteCollectorSentry}
	for _, occurrence := range occurrences {
		var request struct {
			URL string `json:"url"`
		}
		if occurrence.Request != "" {
			if err := json.Unmarshal([]byte(occurrence.Request), &request); err != nil {
				return installStatusResponse{}, err
			}
		}
		// A server client authenticates with a token and can omit the address.
		if request.URL == "" || isOriginAllowed(site.AllowedOrigin, "", "", request.URL) {
			sentryStatus.LastAcceptedAt = occurrence.ReceivedAt.Unix()
			sentryStatus.Origin = normalizeOriginValue(request.URL)
			break
		}
	}
	trafficStatus, err := trafficInstallStatus(siteRecords, site)
	if err != nil {
		return installStatusResponse{}, err
	}
	return installStatusResponse{
		SiteID: site.ID,
		Collectors: []collectorStatusRecord{
			collectorStatus(site, model.SiteCollectorWidget, feedbackEvents),
			collectorStatus(site, model.SiteCollectorSubscribe, subscriberEvents),
			trafficStatus,
			sentryStatus,
		},
		BlockedOrigins: blockedOriginRecords(site, blocked),
	}, nil
}

func trafficInstallStatus(siteRecords *gorm.DB, site model.Site) (collectorStatusRecord, error) {
	if site.TrafficProfile == model.TrafficProfileAggregate {
		var counts []model.SiteVisitCount
		if err := siteRecords.Order("date desc").Limit(1).Find(&counts).Error; err != nil {
			return collectorStatusRecord{}, err
		}
		status := collectorStatusRecord{Collector: model.SiteCollectorTraffic}
		if len(counts) > 0 {
			status.LastAcceptedDate = counts[0].Date
		}
		return status, nil
	}
	var visits []model.SiteVisit
	if err := siteRecords.Select("url", "occurred_at").Where(map[string]any{"is_bot": false}).Order("occurred_at desc").Find(&visits).Error; err != nil {
		return collectorStatusRecord{}, err
	}
	events := make([]acceptedEvent, 0, len(visits))
	for _, visit := range visits {
		events = append(events, acceptedEvent{receivedAt: visit.OccurredAt, address: visit.URL})
	}
	return collectorStatus(site, model.SiteCollectorTraffic, events), nil
}

// collectorStatus uses the newest event from an allowed origin, because the
// dashboard test pages send events from the LoopAware origin.
func collectorStatus(site model.Site, collector model.SiteCollector, events []acceptedEvent) collectorStatusRecord {
	status := collectorStatusRecord{Collector: collector}
	for _, event := range events {
		if isOriginAllowed(collectorAllowedOrigins(site, collector), "", "", event.address) {
			status.LastAcceptedAt = event.receivedAt.Unix()
			status.Origin = normalizeOriginValue(event.address)
			break
		}
	}
	return status
}

func collectorAllowedOrigins(site model.Site, collector model.SiteCollector) string {
	switch collector {
	case model.SiteCollectorWidget:
		return mergedAllowedOrigins(site.AllowedOrigin, site.WidgetAllowedOrigins)
	case model.SiteCollectorSubscribe:
		return mergedAllowedOrigins(site.AllowedOrigin, site.SubscribeAllowedOrigins)
	case model.SiteCollectorTraffic:
		return mergedAllowedOrigins(site.AllowedOrigin, site.TrafficAllowedOrigins)
	default:
		return site.AllowedOrigin
	}
}

// blockedOriginRecords groups recent rejections by origin and omits an origin
// that the operator allowed after the rejection.
func blockedOriginRecords(site model.Site, blocked []model.SiteBlockedOrigin) []blockedOriginRecord {
	oldest := time.Now().Add(-blockedOriginWindow)
	records := make([]blockedOriginRecord, 0, len(blocked))
	positions := make(map[string]int, len(blocked))
	for _, rejection := range blocked {
		if rejection.LastRejectedAt.Before(oldest) || isOriginAllowed(collectorAllowedOrigins(site, rejection.Collector), rejection.Origin, "", "") {
			continue
		}
		position, grouped := positions[rejection.Origin]
		if !grouped {
			position = len(records)
			positions[rejection.Origin] = position
			records = append(records, blockedOriginRecord{Origin: rejection.Origin, LastRejectedAt: rejection.LastRejectedAt.Unix()})
		}
		records[position].Collectors = append(records[position].Collectors, rejection.Collector)
	}
	for _, record := range records {
		sort.Slice(record.Collectors, func(first int, second int) bool { return record.Collectors[first] < record.Collectors[second] })
	}
	return records
}
