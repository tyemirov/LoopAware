package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gen/field"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
)

const (
	// VisitCountsPath is the aggregate collector's public resource path.
	VisitCountsPath                  = "/public/sites/:id/visit-counts"
	visitCountsBodyLimit             = 256
	errorValueTrafficProfileConflict = "traffic_profile_conflict"
)

// NewVisitCountHandler constructs the aggregate collector with its storage and UTC clock.
func NewVisitCountHandler(database *gorm.DB, now func() time.Time) gin.HandlerFunc {
	return (&visitCountHandler{database: database, now: now, blockedOrigins: newBlockedOriginRecorder(database, nil)}).collect
}

type visitCountHandler struct {
	database       *gorm.DB
	now            func() time.Time
	blockedOrigins *blockedOriginRecorder
}

func (h *visitCountHandler) collect(context *gin.Context) {
	context.Header("Cache-Control", "no-store")
	if context.Request.URL.RawQuery != "" {
		context.JSON(http.StatusBadRequest, gin.H{jsonKeyError: errorValueInvalidJSON})
		return
	}
	mediaType, _, mediaErr := mime.ParseMediaType(context.GetHeader("Content-Type"))
	if mediaErr != nil || mediaType != "application/json" {
		context.JSON(http.StatusUnsupportedMediaType, gin.H{jsonKeyError: errorValueInvalidJSON})
		return
	}
	body, readErr := io.ReadAll(http.MaxBytesReader(context.Writer, context.Request.Body, visitCountsBodyLimit))
	if readErr != nil {
		context.JSON(http.StatusRequestEntityTooLarge, gin.H{jsonKeyError: errorValueInvalidJSON})
		return
	}
	var payload map[string]json.RawMessage
	if json.Unmarshal(body, &payload) != nil || payload == nil || len(payload) != 0 || !bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) {
		context.JSON(http.StatusBadRequest, gin.H{jsonKeyError: errorValueInvalidJSON})
		return
	}
	siteID := strings.TrimSpace(context.Param("id"))
	if siteID == "" {
		context.JSON(http.StatusBadRequest, gin.H{jsonKeyError: errorValueMissingSite})
		return
	}
	database := h.database.Session(&gorm.Session{Logger: logger.Discard}).WithContext(context.Request.Context())
	origin := strings.TrimSpace(context.GetHeader("Origin"))
	operation := storageSiteLookup
	// The site profile and origin must authorize the same transaction that updates the counter.
	err := database.Transaction(func(tx *gorm.DB) error {
		site, err := lookupTrafficSite(tx, siteID)
		if err != nil {
			return err
		}
		if site.TrafficProfile != model.TrafficProfileAggregate {
			return errCountProfile
		}
		if !isOriginAllowed(mergedAllowedOrigins(site.AllowedOrigin, site.TrafficAllowedOrigins), origin, "", "") {
			return errCountOrigin
		}
		operation = storageCountSave
		count := model.SiteVisitCount{SiteID: site.ID, Date: h.now().UTC().Format(visitTrendDateFormat), Count: 1}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "site_id"}, {Name: "date"}},
			DoUpdates: clause.Assignments(map[string]any{"count": field.NewInt64("", "count").Add(1)}),
		}).Create(&count).Error
	})
	if operation == storageCountSave {
		observeStorage(context, storageSiteLookup, nil)
	}
	switch {
	case err == nil:
		observeStorage(context, storageCountSave, nil)
		context.Status(http.StatusNoContent)
	case operation == storageSiteLookup && errors.Is(err, gorm.ErrRecordNotFound):
		context.JSON(http.StatusNotFound, gin.H{jsonKeyError: errorValueUnknownSite})
	case errors.Is(err, errCountProfile):
		context.JSON(http.StatusConflict, gin.H{jsonKeyError: errorValueTrafficProfileConflict})
	case errors.Is(err, errCountOrigin):
		h.blockedOrigins.record(context, siteID, model.SiteCollectorTraffic, origin)
		context.JSON(http.StatusForbidden, gin.H{jsonKeyError: "origin_forbidden"})
	default:
		storageUnavailable(context, operation, err)
	}
}

var (
	errCountProfile = errors.New("site does not accept aggregate counts")
	errCountOrigin  = errors.New("origin cannot submit aggregate counts")
)

// VisitCountHandler supplies the aggregate collector for the public API.
func (h *PublicHandlers) VisitCountHandler() gin.HandlerFunc {
	return (&visitCountHandler{database: h.database, now: time.Now, blockedOrigins: h.blockedOrigins}).collect
}
