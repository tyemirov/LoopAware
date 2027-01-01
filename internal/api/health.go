package api

import (
	"context"
	"net/http"
	"time"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// HealthPath is the public readiness resource.
const HealthPath = "/healthz"

// Health checks a real table read, including time spent waiting for the pool.
func (h *PublicHandlers) Health(request *gin.Context) {
	request.Header("Cache-Control", "no-store")
	probeContext, cancel := context.WithTimeout(request.Request.Context(), time.Second)
	defer cancel()
	// A driver ping can succeed during an exclusive file lock. An empty sites
	// table is healthy, so the read must also succeed when it returns no rows.
	probe := h.database.Session(&gorm.Session{Context: probeContext, Logger: logger.Discard})
	var siteIDs []string
	err := probe.Model(&model.Site{}).Limit(1).Pluck("ID", &siteIDs).Error
	observeStorage(request, storageHealth, err)
	if err != nil {
		h.logger.Error("health_probe_failed")
		request.JSON(http.StatusServiceUnavailable, gin.H{"status": "unavailable"})
		return
	}
	request.JSON(http.StatusOK, gin.H{"status": "ok"})
}
