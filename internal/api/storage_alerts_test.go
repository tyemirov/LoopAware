package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
	"github.com/MarkoPoloResearchLab/loopaware/internal/storage"
	"github.com/MarkoPoloResearchLab/loopaware/internal/testutil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"
)

const (
	storageFirstAdmin   = "first@example.org"
	storageSecondAdmin  = "second@example.org"
	storagePrivateValue = "private-value"
)

type storageAlertSender func(context.Context, string, string, string) error

func (send storageAlertSender) SendEmail(deliveryContext context.Context, recipient, subject, message string) error {
	return send(deliveryContext, recipient, subject, message)
}

func storageAlertRequest(middleware gin.HandlerFunc) *gin.Context {
	request, _ := gin.CreateTestContext(httptest.NewRecorder())
	request.Request = httptest.NewRequest(http.MethodGet, "/"+storagePrivateValue, nil)
	middleware(request)
	return request
}

func TestStorageAlertIgnoresMissingAndCanceledRequests(testingT *testing.T) {
	synctest.Test(testingT, func(testingT *testing.T) {
		sender := &recordingSiteHealthEmailSender{}
		middleware, stop := NewStorageAlerts(zap.NewNop(), sender, []string{storageFirstAdmin})
		defer stop()
		request := storageAlertRequest(middleware)
		for _, ignored := range []error{gorm.ErrRecordNotFound, context.Canceled, context.DeadlineExceeded} {
			observeStorage(request, storageSiteLookup, fmt.Errorf("lookup: %w", ignored))
		}
		canceled, cancel := context.WithCancel(request.Request.Context())
		request.Request = request.Request.WithContext(canceled)
		cancel()
		observeStorage(request, storageSiteLookup, errors.New(storagePrivateValue))
		synctest.Wait()
		require.Empty(testingT, sender.calls)
	})
}

func TestStorageAlertRetriesOnlyFailedRecipientsAndRearmsAfterRecovery(testingT *testing.T) {
	synctest.Test(testingT, func(testingT *testing.T) {
		logCore, logs := observer.New(zap.InfoLevel)
		var attempts []string
		var messages []string
		sender := storageAlertSender(func(_ context.Context, recipient, subject, message string) error {
			attempts = append(attempts, recipient)
			messages = append(messages, subject+" "+message)
			if recipient == storageSecondAdmin && len(attempts) == 2 {
				return errors.New(storagePrivateValue)
			}
			return nil
		})
		middleware, stop := NewStorageAlerts(zap.New(logCore), sender, []string{storageFirstAdmin, " FIRST@example.org ", storageSecondAdmin})
		defer stop()
		request := storageAlertRequest(middleware)
		failure := errors.New(storagePrivateValue)
		observeStorage(request, storageVisitSave, failure)
		synctest.Wait()
		require.Equal(testingT, []string{storageFirstAdmin, storageSecondAdmin}, attempts)
		require.Equal(testingT, 1, logs.FilterMessage("storage_alert_delivery_failed").Len())
		observeStorage(request, storageSiteLookup, nil)
		observeStorage(request, storageVisitSave, failure)
		synctest.Wait()
		observeStorage(request, storageVisitSave, failure)
		synctest.Wait()
		require.Equal(testingT, []string{storageFirstAdmin, storageSecondAdmin, storageSecondAdmin}, attempts)
		observeStorage(request, storageVisitSave, nil)
		observeStorage(request, storageVisitSave, failure)
		synctest.Wait()
		require.Equal(testingT, []string{storageFirstAdmin, storageSecondAdmin}, attempts[3:])
		for _, message := range messages {
			require.Contains(testingT, message, "LoopAware")
			require.Contains(testingT, message, string(storageVisitSave))
			require.NotContains(testingT, message, storagePrivateValue)
			require.NotContains(testingT, message, "@")
		}
		for _, logged := range logs.All() {
			require.NotContains(testingT, fmt.Sprint(logged.Message, logged.ContextMap()), storagePrivateValue)
			require.NotContains(testingT, fmt.Sprint(logged.ContextMap()), "@")
		}
	})
}

func TestStorageAlertBoundsConcurrentFailuresAndStopsDelivery(testingT *testing.T) {
	synctest.Test(testingT, func(testingT *testing.T) {
		release := make(chan struct{})
		var attempts, canceled int
		sender := storageAlertSender(func(delivery context.Context, _, _, _ string) error {
			attempts++
			select {
			case <-delivery.Done():
				canceled++
				return delivery.Err()
			case <-release:
				return nil
			}
		})
		middleware, stop := NewStorageAlerts(zap.NewNop(), sender, []string{storageFirstAdmin})
		defer stop()
		request := storageAlertRequest(middleware)
		lifetime, cancel := context.WithCancel(request.Request.Context())
		request.Request = request.Request.WithContext(lifetime)
		failure := errors.New(storagePrivateValue)
		observeStorage(request, storageCountSave, failure)
		cancel()
		synctest.Wait()
		require.Equal(testingT, 1, attempts)
		require.Zero(testingT, canceled)

		next := storageAlertRequest(middleware)
		for range 24 {
			go observeStorage(next, storageCountSave, failure)
		}
		synctest.Wait()
		require.Equal(testingT, 1, attempts)
		observeStorage(next, storageCountSave, nil)
		observeStorage(next, storageCountSave, failure)
		synctest.Wait()
		require.Equal(testingT, 1, attempts)
		release <- struct{}{}
		synctest.Wait()
		require.Equal(testingT, 2, attempts)
		stop()
		require.Equal(testingT, 1, canceled)
		observeStorage(next, storageHealth, failure)
		synctest.Wait()
		require.Equal(testingT, 2, attempts)
	})
}

func TestStorageAlertReportsUnavailableRecipientsOncePerIncident(testingT *testing.T) {
	logCore, logs := observer.New(zap.InfoLevel)
	sender := &recordingSiteHealthEmailSender{}
	middleware, stop := NewStorageAlerts(zap.New(logCore), sender, []string{storagePrivateValue})
	request := storageAlertRequest(middleware)
	failure := errors.New(storagePrivateValue)
	observeStorage(request, storageSiteLookup, failure)
	observeStorage(request, storageSiteLookup, failure)
	stop()
	require.Empty(testingT, sender.calls)
	require.Equal(testingT, 1, logs.FilterMessage("storage_alert_invalid_admin").Len())
	require.Equal(testingT, 1, logs.FilterMessage("storage_alert_missing_admins").Len())
	require.NotContains(testingT, fmt.Sprint(logs.All()), storagePrivateValue)
}

func TestStorageAlertScopesTrafficReadsByRouteTemplate(testingT *testing.T) {
	synctest.Test(testingT, func(testingT *testing.T) {
		sender := &recordingSiteHealthEmailSender{}
		middleware, stop := NewStorageAlerts(zap.NewNop(), sender, []string{storageFirstAdmin})
		defer stop()
		router := gin.New()
		router.Use(middleware)
		var result error
		read := func(request *gin.Context) {
			observeStorage(request, storageTrafficRead, result)
		}
		router.GET("/sites/:id/stats", read)
		router.GET("/sites/:id/trend", read)
		report := func(path string, readErr error) {
			result = readErr
			router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
			synctest.Wait()
		}
		failure := errors.New(storagePrivateValue)
		report("/sites/private-value/stats", failure)
		report("/sites/another-site/trend", nil)
		report("/sites/another-site/stats", failure)
		require.Len(testingT, sender.calls, 1)
		require.Contains(testingT, sender.calls[0].message, "/sites/:id/stats")
		require.NotContains(testingT, sender.calls[0].message, storagePrivateValue)
		report("/sites/private-value/trend", failure)
		require.Len(testingT, sender.calls, 2)
		require.Contains(testingT, sender.calls[1].message, "/sites/:id/trend")
		report("/sites/private-value/stats", nil)
		report("/sites/another-site/stats", failure)
		require.Len(testingT, sender.calls, 3)
	})
}

func TestStorageAlertCollectorSaveFailureAndRecovery(testingT *testing.T) {
	const unavailableTable = "unavailable_visits"
	for _, scenario := range []struct {
		profile   model.TrafficProfile
		operation storageOperation
		table     any
		success   int
	}{
		{model.TrafficProfileDetailed, storageVisitSave, &model.SiteVisit{}, http.StatusOK},
		{model.TrafficProfileAggregate, storageCountSave, &model.SiteVisitCount{}, http.StatusNoContent},
	} {
		testingT.Run(string(scenario.profile), func(testingT *testing.T) {
			fixture := testutil.NewSQLiteTestDatabase(testingT)
			database, err := storage.OpenDatabase(fixture.Configuration())
			require.NoError(testingT, err)
			pool, err := database.DB()
			require.NoError(testingT, err)
			defer pool.Close()
			require.NoError(testingT, storage.AutoMigrate(database))
			site := model.Site{ID: storage.NewID(), Name: storagePrivateValue, AllowedOrigin: "https://collector.example.org", TrafficProfile: scenario.profile}
			require.NoError(testingT, database.Create(&site).Error)
			handlers := NewPublicHandlers(database, zap.NewNop(), nil, nil, nil, nil, false, site.AllowedOrigin, "test-secret", nil, VisitCollectionPolicy{})
			mailbox := make(chan string, 4)
			sender := storageAlertSender(func(_ context.Context, _, _, message string) error {
				mailbox <- message
				return nil
			})
			logCore, logs := observer.New(zap.InfoLevel)
			middleware, stop := NewStorageAlerts(zap.New(logCore), sender, []string{storageFirstAdmin})
			defer stop()
			router := gin.New()
			router.Use(middleware)
			router.GET(visitCollectionPath, handlers.CollectVisit)
			router.POST(VisitCountsPath, NewVisitCountHandler(database, func() time.Time {
				return time.Date(2026, time.December, 31, 12, 0, 0, 0, time.UTC)
			}))
			server := httptest.NewServer(router)
			defer server.Close()
			collect := func(expected int) {
				testingT.Helper()
				method := http.MethodGet
				path := visitCollectionPath + "?site_id=" + site.ID + "&url=" + site.AllowedOrigin + "/" + storagePrivateValue
				var body io.Reader
				if scenario.profile == model.TrafficProfileAggregate {
					method = http.MethodPost
					path = strings.Replace(VisitCountsPath, ":id", site.ID, 1)
					body = strings.NewReader("{}")
				}
				request, err := http.NewRequestWithContext(testingT.Context(), method, server.URL+path, body)
				require.NoError(testingT, err)
				request.Header.Set("Origin", site.AllowedOrigin)
				request.Header.Set("Content-Type", "application/json")
				response, err := server.Client().Do(request)
				require.NoError(testingT, err)
				defer response.Body.Close()
				payload, err := io.ReadAll(response.Body)
				require.NoError(testingT, err)
				require.Equal(testingT, expected, response.StatusCode, string(payload))
				if expected == http.StatusServiceUnavailable {
					require.Equal(testingT, "no-store", response.Header.Get("Cache-Control"))
					require.JSONEq(testingT, `{"error":"storage_unavailable"}`, string(payload))
				}
			}
			for incident := 1; incident <= 2; incident++ {
				require.NoError(testingT, database.Migrator().RenameTable(scenario.table, unavailableTable))
				collect(http.StatusServiceUnavailable)
				collect(http.StatusServiceUnavailable)
				require.Equal(testingT, incident, logs.FilterMessage("storage_operation_failed").Len())
				message := <-mailbox
				require.Contains(testingT, message, string(scenario.operation))
				require.NotContains(testingT, message, site.ID)
				require.NotContains(testingT, message, storagePrivateValue)
				require.NotContains(testingT, message, unavailableTable)
				require.NoError(testingT, database.Migrator().RenameTable(unavailableTable, scenario.table))
				collect(scenario.success)
			}
			stop()
			require.Empty(testingT, mailbox)
			if scenario.profile == model.TrafficProfileAggregate {
				var total model.SiteVisitCount
				require.NoError(testingT, database.First(&total, &model.SiteVisitCount{SiteID: site.ID}).Error)
				require.Equal(testingT, int64(2), total.Count)
			} else {
				var visits int64
				require.NoError(testingT, database.Model(&model.SiteVisit{}).Count(&visits).Error)
				require.Equal(testingT, int64(2), visits)
			}
		})
	}
}
