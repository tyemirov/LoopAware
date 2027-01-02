package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"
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
	// trafficTestPagePath is the dashboard page that records sample visits.
	trafficTestPagePath = "/app/traffic-test"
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

// blockedOriginRecorder stores the origins that the collectors of a site reject.
type blockedOriginRecorder struct {
	database *gorm.DB
	logger   *zap.Logger
	backoff  *blockedOriginBackoff
}

func newBlockedOriginRecorder(database *gorm.DB, logger *zap.Logger) *blockedOriginRecorder {
	return &blockedOriginRecorder{database: database, logger: logger, backoff: newBlockedOriginBackoff()}
}

// record remembers an origin that a collector rejected, for the install status
// of the site. A storage failure does not change the response.
func (recorder *blockedOriginRecorder) record(context *gin.Context, siteID string, collector model.SiteCollector, addresses ...string) {
	origin := ""
	for _, address := range addresses {
		if origin = normalizeOriginValue(address); origin != "" {
			break
		}
	}
	if len(origin) > blockedOriginMaxLength || !isAllowableOrigin(origin) {
		return
	}
	now := time.Now().UTC()
	blocked := model.SiteBlockedOrigin{SiteID: siteID, Collector: collector, Origin: origin, LastRejectedAt: now}
	err := recorder.database.WithContext(context.Request.Context()).Transaction(func(transaction *gorm.DB) error {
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
		if !known && !recorder.backoff.admit(blockedOriginClientName(siteID, context.ClientIP()), origin, now) {
			return nil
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
	if err != nil && recorder.logger != nil {
		recorder.logger.Warn("record_blocked_origin_failed", zap.String("site_id", siteID), zap.Error(err))
	}
}

// isAllowableOrigin reports whether an operator can add the origin to the
// allowed origins. A list separator in the host, including Unicode whitespace,
// would add other origins. Browsers send only printable ASCII origins.
func isAllowableOrigin(origin string) bool {
	return (strings.HasPrefix(origin, urlSchemeHTTP+"://") || strings.HasPrefix(origin, urlSchemeHTTPS+"://")) && !strings.ContainsFunc(origin, func(character rune) bool {
		return character <= ' ' || character > '~' || character == ',' || character == ';'
	})
}

// isTrafficTestVisit reports whether the dashboard test page sent the visit. The
// page sends its own address as the referrer and the address of the site as the URL.
func isTrafficTestVisit(referrer string) bool {
	parsedReferrer, err := url.Parse(referrer)
	return err == nil && strings.TrimSuffix(parsedReferrer.Path, "/") == trafficTestPagePath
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
		siteRecords.Select("source_url", "consent_at").Order("consent_at desc").Find(&subscribers).Error,
		siteRecords.Select("request", "created_at").Order("created_at desc").Limit(1).Find(&occurrences).Error,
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
		// A repeated subscription renews the consent time of the stored subscriber.
		subscriberEvents = append(subscriberEvents, acceptedEvent{receivedAt: subscriber.ConsentAt, address: subscriber.SourceURL})
	}
	sentryStatus := collectorStatusRecord{Collector: model.SiteCollectorSentry}
	// Each stored error passed the origin or token check. A server client can send
	// any request fields, and ReceivedAt holds the time that the client reported.
	for _, occurrence := range occurrences {
		var request map[string]any
		if occurrence.Request != "" {
			if err := json.Unmarshal([]byte(occurrence.Request), &request); err != nil {
				return installStatusResponse{}, err
			}
		}
		address, _ := request["url"].(string)
		sentryStatus.LastAcceptedAt = occurrence.CreatedAt.Unix()
		sentryStatus.Origin = normalizeOriginValue(address)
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
	// The query excludes sample visits, so that they do not fill the scan limit.
	sampleVisits := clause.Not(clause.Like{Column: clause.Column{Name: "referrer"}, Value: "%" + trafficTestPagePath + "%"})
	var visits []model.SiteVisit
	if err := siteRecords.Select("url", "occurred_at").Where(map[string]any{"is_bot": false}).Where(sampleVisits).Order("occurred_at desc").Find(&visits).Error; err != nil {
		return collectorStatusRecord{}, err
	}
	events := make([]acceptedEvent, 0, len(visits))
	for _, visit := range visits {
		events = append(events, acceptedEvent{receivedAt: visit.OccurredAt, address: visit.URL})
	}
	return collectorStatus(site, model.SiteCollectorTraffic, events), nil
}

// collectorStatus uses the newest event from an allowed origin, because the
// subscribe test page sends events from the LoopAware origin.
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
