package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MarkoPoloResearchLab/loopaware/internal/storage"
	"github.com/MarkoPoloResearchLab/loopaware/internal/testutil"
	"github.com/stretchr/testify/require"
	pingwin "github.com/tyemirov/pingwin/pkg/grpcapi"
	"google.golang.org/grpc"
	"gorm.io/gorm"
)

type storageAlertMailbox struct {
	pingwin.UnimplementedNotificationServiceServer
	deliveries chan *pingwin.NotificationRequest
}

func (mailbox *storageAlertMailbox) SendNotification(_ context.Context, request *pingwin.NotificationRequest) (*pingwin.NotificationResponse, error) {
	mailbox.deliveries <- request
	return &pingwin.NotificationResponse{Status: pingwin.Status_SENT}, nil
}

func TestStorageAlertsReachConfiguredAdminsWithDatabaseUnavailable(testingT *testing.T) {
	listener, err := net.Listen("tcp", testServerAddress)
	require.NoError(testingT, err)
	provider := grpc.NewServer()
	mailbox := &storageAlertMailbox{deliveries: make(chan *pingwin.NotificationRequest, 4)}
	pingwin.RegisterNotificationServiceServer(provider, mailbox)
	go func() { _ = provider.Serve(listener) }()
	defer provider.Stop()

	fixture := testutil.NewSQLiteTestDatabase(testingT)
	configuration := strings.Replace(validServerConfigYAML(listener.Addr().String()), testDatabaseDSNValue, fixture.DataSourceName(), 1)
	configuration = strings.Replace(configuration, "traffic_report_emails_enabled: true", "traffic_report_emails_enabled: false", 1)
	application := NewServerApplication()
	var database *gorm.DB
	application.WithDatabaseOpener(func(config storage.Config) (*gorm.DB, error) {
		opened, openErr := storage.OpenDatabase(config)
		database = opened
		return opened, openErr
	})
	application.WithServerRunner(func(server *http.Server) error {
		httpServer := httptest.NewServer(server.Handler)
		defer httpServer.Close()
		probe := func(expected int) {
			testingT.Helper()
			response, err := httpServer.Client().Get(httpServer.URL + healthRoute)
			require.NoError(testingT, err)
			require.NoError(testingT, response.Body.Close())
			require.Equal(testingT, expected, response.StatusCode)
		}
		probe(http.StatusOK)
		pool, err := database.DB()
		require.NoError(testingT, err)
		require.NoError(testingT, pool.Close())
		probe(http.StatusServiceUnavailable)
		probe(http.StatusServiceUnavailable)
		var recipients []string
		for range 2 {
			delivery := <-mailbox.deliveries
			require.Equal(testingT, pingwin.NotificationType_EMAIL, delivery.GetNotificationType())
			require.Contains(testingT, delivery.GetSubject(), "LoopAware")
			require.Contains(testingT, delivery.GetMessage(), "health check")
			require.NotContains(testingT, delivery.GetMessage(), fixture.DataSourceName())
			recipients = append(recipients, delivery.GetRecipient())
		}
		require.ElementsMatch(testingT, []string{"admin@example.com", "owner@example.com"}, recipients)
		return http.ErrServerClosed
	})
	command, err := application.Command()
	require.NoError(testingT, err)
	require.NoError(testingT, command.Flags().Set(flagNameConfigFile, writeServerConfig(testingT, configuration)))
	require.NoError(testingT, application.runCommand(command, nil))
	require.Empty(testingT, mailbox.deliveries)
}
