package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type storageOperation string

const (
	storageHealth      storageOperation = "health check"
	storageSiteLookup  storageOperation = "site lookup"
	storageMembership  storageOperation = "team membership lookup"
	storageTrafficRead storageOperation = "traffic read"
	storageVisitSave   storageOperation = "visit save"
	storageCountSave   storageOperation = "daily count save"
)

type storageAlertsKey struct{}

type storageIncident struct {
	unsent []string
}

type storageAlerts struct {
	logger     *zap.Logger
	sender     EmailSender
	recipients []string
	lifetime   context.Context
	mutex      sync.Mutex
	active     map[storageOperation]*storageIncident
	sending    map[storageOperation]bool
	deliveries sync.WaitGroup
}

// NewStorageAlerts connects storage observations to administrator email.
// Call the returned shutdown function before closing the sender.
func NewStorageAlerts(logger *zap.Logger, sender EmailSender, administrators []string) (gin.HandlerFunc, func()) {
	lifetime, cancel := context.WithCancel(context.Background())
	alerts := &storageAlerts{
		logger:   logger,
		sender:   sender,
		lifetime: lifetime,
		active:   make(map[storageOperation]*storageIncident),
		sending:  make(map[storageOperation]bool),
	}
	for _, administrator := range administrators {
		address, err := model.NormalizeSiteRecipientEmail(administrator)
		if err != nil {
			logger.Error("storage_alert_invalid_admin")
			continue
		}
		if !slices.Contains(alerts.recipients, address) {
			alerts.recipients = append(alerts.recipients, address)
		}
	}
	middleware := func(request *gin.Context) {
		request.Set(storageAlertsKey{}, alerts)
		request.Next()
	}
	shutdown := func() {
		alerts.mutex.Lock()
		cancel()
		alerts.mutex.Unlock()
		alerts.deliveries.Wait()
	}
	return middleware, shutdown
}

func observeStorage(request *gin.Context, operation storageOperation, err error) {
	configured, exists := request.Get(storageAlertsKey{})
	if !exists || request.Request.Context().Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, gorm.ErrRecordNotFound) {
		return
	}
	// A caller's deadline is cancellation. A probe that exhausts its own
	// database budget while the caller is still connected is an incident.
	if operation != storageHealth && errors.Is(err, context.DeadlineExceeded) {
		return
	}
	if operation == storageTrafficRead {
		// Gin supplies a fixed route template, never a site ID or query string.
		operation += " " + storageOperation(request.FullPath())
	}
	alerts := configured.(*storageAlerts)
	alerts.mutex.Lock()
	defer alerts.mutex.Unlock()
	if alerts.lifetime.Err() != nil {
		return
	}
	if err == nil {
		delete(alerts.active, operation)
		return
	}
	incident := alerts.active[operation]
	if incident == nil {
		incident = &storageIncident{unsent: alerts.recipients}
		alerts.active[operation] = incident
		alerts.logger.Error("storage_operation_failed", zap.String("operation", string(operation)))
		if len(alerts.recipients) == 0 {
			alerts.logger.Error("storage_alert_missing_admins", zap.String("operation", string(operation)))
		}
	}
	if len(incident.unsent) > 0 && !alerts.sending[operation] {
		alerts.dispatch(operation, incident)
	}
}

// The caller holds the mutex. Each operation has at most one delivery in
// progress. A new incident during delivery replaces any pending incident.
func (alerts *storageAlerts) dispatch(operation storageOperation, incident *storageIncident) {
	alerts.sending[operation] = true
	alerts.deliveries.Go(func() {
		subject := "LoopAware storage failure"
		message := fmt.Sprintf("LoopAware could not complete a %s. Check the API logs and database availability.", operation)
		var failed []string
		for _, recipient := range incident.unsent {
			if err := alerts.sender.SendEmail(alerts.lifetime, recipient, subject, message); err != nil {
				failed = append(failed, recipient)
				alerts.logger.Error("storage_alert_delivery_failed", zap.String("operation", string(operation)))
			}
		}

		alerts.mutex.Lock()
		defer alerts.mutex.Unlock()
		delete(alerts.sending, operation)
		incident.unsent = failed
		if current := alerts.active[operation]; current != nil && current != incident && alerts.lifetime.Err() == nil {
			alerts.dispatch(operation, current)
		}
	})
}
