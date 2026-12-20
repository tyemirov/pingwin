//go:build integration

package main

import (
	"context"
	"crypto/x509"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tyemirov/pingwin/internal/config"
	"github.com/tyemirov/pingwin/internal/model"
	"github.com/tyemirov/pingwin/internal/service"
	"github.com/tyemirov/pingwin/pkg/client"
	"github.com/tyemirov/pingwin/pkg/grpcapi"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type recordingTLSDelivery struct {
	calls atomic.Int32
}

func (delivery *recordingTLSDelivery) SendEmail(context.Context, string, string, string, []model.EmailAttachment) error {
	delivery.calls.Add(1)
	return nil
}

func TestIntegrationNotificationClientTLS(testHandle *testing.T) {
	// Limit the synthetic root store to a child process. The production client
	// always uses normal certificate and hostname verification.
	const childVariable = "PINGWIN_TEST_TLS_CHILD"
	if os.Getenv(childVariable) != "1" {
		ctx, cancel := context.WithTimeout(testHandle.Context(), 15*time.Second)
		defer cancel()
		child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestIntegrationNotificationClientTLS$", "-test.v")
		child.Env = append(os.Environ(), childVariable+"=1", "GODEBUG=x509usefallbackroots=1")
		if output, err := child.CombinedOutput(); err != nil {
			testHandle.Fatalf("TLS integration: %v\n%s", err, output)
		}
		return
	}

	repository, apiKey, database := newCredentialTestRepository(testHandle)
	if err := database.AutoMigrate(&model.Notification{}, &model.NotificationAttachment{}); err != nil {
		testHandle.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	delivery := &recordingTLSDelivery{}
	notifications := service.NewNotificationServiceWithSenders(database, logger, config.Config{
		ConnectionTimeoutSec: 2, OperationTimeoutSec: 3,
	}, repository, delivery, nil)
	server := grpc.NewServer(grpc.UnaryInterceptor(buildCredentialInterceptor(logger, repository)))
	testHandle.Cleanup(server.Stop)
	grpcapi.RegisterNotificationServiceServer(server, &notificationServiceServer{notificationService: notifications, logger: logger})
	endpoint := httptest.NewUnstartedServer(server)
	endpoint.EnableHTTP2 = true
	endpoint.StartTLS()
	testHandle.Cleanup(endpoint.Close)

	newClient := func(address, key string) *client.NotificationClient {
		testHandle.Helper()
		settings, err := client.NewSettings(address, key, client.TransportTLS, 2, 3)
		if err != nil {
			testHandle.Fatal(err)
		}
		sender, err := client.NewNotificationClient(logger, settings)
		if err != nil {
			testHandle.Fatal(err)
		}
		testHandle.Cleanup(func() {
			if err := sender.Close(); err != nil {
				testHandle.Error(err)
			}
		})
		return sender
	}
	request := &grpcapi.NotificationRequest{
		NotificationType: grpcapi.NotificationType_EMAIL, Recipient: "invitee@example.test",
		Subject: "Interview", Message: "A test invitation",
	}
	send := func(sender *client.NotificationClient) (*grpcapi.NotificationResponse, error) {
		ctx, cancel := context.WithTimeout(testHandle.Context(), 3*time.Second)
		defer cancel()
		return sender.SendNotification(ctx, request)
	}
	address := endpoint.Listener.Addr().String()
	if _, err := send(newClient(address, apiKey)); status.Code(err) != codes.Unavailable || !strings.Contains(err.Error(), "certificate") {
		testHandle.Fatalf("untrusted certificate: %v", err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(endpoint.Certificate())
	x509.SetFallbackRoots(roots)
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		testHandle.Fatal(err)
	}
	if _, err := send(newClient(net.JoinHostPort("localhost", port), apiKey)); status.Code(err) != codes.Unavailable || !strings.Contains(err.Error(), "certificate") {
		testHandle.Fatalf("wrong hostname: %v", err)
	}

	invalidKey := strings.Replace(apiKey, "33333333-", "22222222-", 1)
	if _, err := send(newClient(address, invalidKey)); status.Code(err) != codes.Unauthenticated {
		testHandle.Fatalf("invalid tenant key: %v", err)
	}
	if delivery.calls.Load() != 0 {
		testHandle.Fatal("a rejected transport or credential reached the delivery provider")
	}
	sender := newClient(address, apiKey)
	accepted, err := send(sender)
	if err != nil || accepted.GetStatus() != grpcapi.Status_SENT || accepted.GetNotificationId() == "" {
		testHandle.Fatalf("send through TLS: %v, %v", accepted, err)
	}
	record, err := sender.GetNotificationStatus(accepted.GetNotificationId())
	if err != nil || record.GetNotificationId() != accepted.GetNotificationId() || record.GetStatus() != grpcapi.Status_SENT ||
		record.GetRecipient() != request.Recipient || record.GetMessage() != request.Message || delivery.calls.Load() != 1 {
		testHandle.Fatalf("read accepted notification through TLS: %v, %v, deliveries %d", record, err, delivery.calls.Load())
	}
}
