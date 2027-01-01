package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
)

// Only a database operation can mark a report failure as a storage incident.
// Location resolution, invalid report data and disconnected clients have other causes.
var errTrafficStorage = errors.New("traffic storage")

func trafficStorageError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %w", errTrafficStorage, err)
}

func trafficReadFailed(request *gin.Context, err error) {
	if errors.Is(err, errTrafficStorage) {
		storageUnavailable(request, storageTrafficRead, err)
		return
	}
	request.JSON(http.StatusInternalServerError, gin.H{jsonKeyError: errorValueQueryFailed})
}

func storageUnavailable(request *gin.Context, operation storageOperation, err error) {
	observeStorage(request, operation, err)
	request.Header("Cache-Control", "no-store")
	request.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{jsonKeyError: "storage_unavailable"})
}

func lookupTrafficSite(database *gorm.DB, siteID string) (model.Site, error) {
	var site model.Site
	err := database.First(&site, map[string]any{"id": siteID}).Error
	return site, err
}
