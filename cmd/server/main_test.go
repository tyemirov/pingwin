package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/tyemirov/pingwin/internal/config"
	"github.com/tyemirov/pingwin/internal/httpapi"
	"github.com/tyemirov/pingwin/internal/model"
	"github.com/tyemirov/pingwin/internal/service"
	"github.com/tyemirov/pingwin/internal/smtpforwarding"
	"github.com/tyemirov/pingwin/internal/smtpidentity"
	"github.com/tyemirov/pingwin/internal/smtpsubmission"
	"github.com/tyemirov/pingwin/internal/tenant"
	"github.com/tyemirov/pingwin/pkg/grpcapi"
	sessionvalidator "github.com/tyemirov/tauth/pkg/sessionvalidator"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
	"gorm.io/gorm"
)

const (
	testTenantID                    = "11111111-1111-4111-8111-111111111111"
	missingTenantRuntimeMessage     = "missing tenant runtime"
	expectedHandlerNotCalledMessage = "expected handler not to be called"
)

func TestDigestForLogging(t *testing.T) {
	t.Helper()
	value := digestForLogging("User@example.com ")
	if value == "" {
		t.Fatalf("expected digest")
	}
	if value != digestForLogging("user@example.com") {
		t.Fatalf("expected normalized digest")
	}
	if digestForLogging("") != "" {
		t.Fatalf("expected empty digest for empty input")
	}
}

func TestMapGrpcAttachments(t *testing.T) {
	t.Helper()
	source := []*grpcapi.EmailAttachment{
		{Filename: "foo.txt", ContentType: "text/plain", Data: []byte("hello")},
		nil,
	}
	result := mapGrpcAttachments(source)
	if len(result) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(result))
	}
	if len(result[0].Data) == 0 || len(source[0].Data) == 0 {
		t.Fatalf("expected data in attachments")
	}
	if &result[0].Data[0] == &source[0].Data[0] {
		t.Fatalf("expected data copy")
	}
	result[0].Data[0] = 'z'
	if source[0].Data[0] == 'z' {
		t.Fatalf("expected source data unchanged")
	}
	if result[0].Filename != "foo.txt" || result[0].ContentType != "text/plain" {
		t.Fatalf("unexpected attachment contents %+v", result[0])
	}
	if mapGrpcAttachments(nil) != nil {
		t.Fatalf("expected nil when source nil")
	}
}

func TestMapModelAttachments(t *testing.T) {
	t.Helper()
	source := []model.EmailAttachment{
		{Filename: "foo.txt", ContentType: "text/plain", Data: []byte("hello")},
	}
	result := mapModelAttachments(source)
	if len(result) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(result))
	}
	result[0].Data[0] = 'z'
	if source[0].Data[0] == 'z' {
		t.Fatalf("expected copy to avoid aliasing")
	}
	if mapModelAttachments(nil) != nil {
		t.Fatalf("expected nil for empty input")
	}
}

func TestMapGrpcStatuses(t *testing.T) {
	t.Helper()
	statuses := mapGrpcStatuses([]grpcapi.Status{
		grpcapi.Status_QUEUED,
		grpcapi.Status_SENT,
		grpcapi.Status_CANCELLED,
		grpcapi.Status_ERRORED,
		grpcapi.Status_UNKNOWN,
	})
	if len(statuses) != 5 {
		t.Fatalf("expected 5 statuses, got %d", len(statuses))
	}
	if statuses[0] != model.StatusQueued || statuses[2] != model.StatusCancelled || statuses[3] != model.StatusErrored {
		t.Fatalf("unexpected status mapping %v", statuses)
	}
	if mapGrpcStatuses([]grpcapi.Status{grpcapi.Status(99)}) != nil {
		t.Fatalf("expected nil for unsupported statuses")
	}
}

func TestMapModelToGrpcResponse(t *testing.T) {
	t.Helper()
	now := time.Now().UTC()
	scheduled := now.Add(time.Hour)
	resp := mapModelToGrpcResponse(model.NotificationResponse{
		NotificationID:    "notif-1",
		NotificationType:  model.NotificationEmail,
		Recipient:         "user@example.com",
		Subject:           "subject",
		Message:           "body",
		Status:            model.StatusErrored,
		ProviderMessageID: "provider",
		RetryCount:        3,
		CreatedAt:         now,
		UpdatedAt:         now,
		Attachments: []model.EmailAttachment{
			{Filename: "foo.txt", ContentType: "text/plain", Data: []byte("hello")},
		},
	})
	if resp.Status != grpcapi.Status_ERRORED {
		t.Fatalf("expected ERRORED status, got %s", resp.Status.String())
	}
	if resp.ScheduledTime != nil {
		t.Fatalf("expected nil schedule when model has none")
	}

	withSchedule := model.NotificationResponse{
		NotificationID:   "scheduled",
		NotificationType: model.NotificationSMS,
		Status:           model.StatusSent,
		ScheduledFor:     &scheduled,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	resp = mapModelToGrpcResponse(withSchedule)
	if resp.ScheduledTime == nil || resp.ScheduledTime.AsTime().UTC() != scheduled.UTC() {
		t.Fatalf("expected scheduled timestamp to be set")
	}
	if resp.NotificationType != grpcapi.NotificationType_SMS {
		t.Fatalf("expected SMS type, got %v", resp.NotificationType)
	}

	if len(resp.Attachments) != 0 {
		t.Fatalf("unexpected attachments %+v", resp.Attachments)
	}

	cancelled := mapModelToGrpcResponse(model.NotificationResponse{
		NotificationType: model.NotificationEmail,
		Status:           model.StatusCancelled,
		CreatedAt:        now,
		UpdatedAt:        now,
	})
	if cancelled.Status != grpcapi.Status_CANCELLED {
		t.Fatalf("expected cancelled status, got %v", cancelled.Status)
	}
	unknown := mapModelToGrpcResponse(model.NotificationResponse{
		NotificationType: "push",
		Status:           "mystery",
		CreatedAt:        now,
		UpdatedAt:        now,
	})
	if unknown.NotificationType != grpcapi.NotificationType_EMAIL || unknown.Status != grpcapi.Status_UNKNOWN {
		t.Fatalf("expected default type/status, got %v/%v", unknown.NotificationType, unknown.Status)
	}
}

func TestBuildCredentialInterceptor(t *testing.T) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{}))
	repository, rawAPIKey, database := newCredentialTestRepository(t)
	interceptor := buildCredentialInterceptor(logger, repository)
	handler := func(ctx context.Context, req interface{}) (interface{}, error) {
		runtimeConfig, ok := tenant.RuntimeFromContext(ctx)
		if !ok {
			return nil, status.Error(codes.Internal, missingTenantRuntimeMessage)
		}
		return runtimeConfig.Tenant.ID, nil
	}
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+rawAPIKey))
	resp, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{}, handler)
	if err != nil || resp != testTenantID {
		t.Fatalf("expected successful call, err=%v resp=%v", err, resp)
	}

	t.Run("RejectInvalidToken", func(t *testing.T) {
		ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer pgn_1_invalid"))
		_, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{}, handler)
		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("expected unauthenticated, got %v", err)
		}
	})

	t.Run("MissingMetadata", func(t *testing.T) {
		_, err := interceptor(context.Background(), nil, &grpc.UnaryServerInfo{}, handler)
		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("expected unauthenticated for missing metadata, got %v", err)
		}
	})

	t.Run("MissingAuthorization", func(t *testing.T) {
		ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-other", "value"))
		_, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{}, handler)
		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("expected unauthenticated for missing authorization, got %v", err)
		}
	})

	t.Run("InvalidAuthorizationFormat", func(t *testing.T) {
		ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Basic token"))
		_, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{}, handler)
		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("expected unauthenticated for invalid authorization, got %v", err)
		}
	})

	t.Run("UnknownCredential", func(t *testing.T) {
		unknownID := "22222222-2222-4222-8222-222222222222"
		unknownKey := "pgn_1_" + unknownID + "_" + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))
		ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+unknownKey))
		_, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{}, handler)
		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("expected unauthenticated, got %v", err)
		}
	})

	t.Run("CredentialStorageFailure", func(t *testing.T) {
		sqlDatabase, databaseErr := database.DB()
		if databaseErr != nil {
			t.Fatalf("get SQL database: %v", databaseErr)
		}
		if closeErr := sqlDatabase.Close(); closeErr != nil {
			t.Fatalf("close SQL database: %v", closeErr)
		}
		ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+rawAPIKey))
		_, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{}, handler)
		if status.Code(err) != codes.Internal {
			t.Fatalf("expected internal storage error, got %v", err)
		}
	})
}

func TestBuildCredentialInterceptorRejectsMissingRepository(testHandle *testing.T) {
	testHandle.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{}))
	interceptor := buildCredentialInterceptor(logger, nil)
	handlerCalled := false
	handler := func(ctx context.Context, req interface{}) (interface{}, error) {
		handlerCalled = true
		return "ok", nil
	}
	_, err := interceptor(context.Background(), &grpcapi.NotificationRequest{}, &grpc.UnaryServerInfo{}, handler)
	if status.Code(err) != codes.Internal {
		testHandle.Fatalf("expected internal error, got %v", err)
	}
	if handlerCalled {
		testHandle.Fatal(expectedHandlerNotCalledMessage)
	}
}

func TestNotificationServiceServerHandlers(testHandle *testing.T) {
	testHandle.Helper()
	now := time.Now().UTC()
	scheduled := now.Add(time.Hour)
	service := &recordingNotificationService{
		response: model.NotificationResponse{
			NotificationID:    "notif-one",
			NotificationType:  model.NotificationEmail,
			Recipient:         "user@example.com",
			Subject:           "Subject",
			Message:           "Body",
			Status:            model.StatusSent,
			ProviderMessageID: "provider",
			RetryCount:        1,
			CreatedAt:         now,
			UpdatedAt:         now,
			ScheduledFor:      &scheduled,
			TenantID:          testTenantID,
		},
		listResponses: []model.NotificationResponse{
			{
				NotificationID:   "notif-list",
				NotificationType: model.NotificationSMS,
				Recipient:        "+15551234567",
				Message:          "Body",
				Status:           model.StatusQueued,
				CreatedAt:        now,
				UpdatedAt:        now,
				TenantID:         testTenantID,
			},
		},
	}
	server := &notificationServiceServer{
		notificationService: service,
		logger:              slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{})),
	}
	ctx := context.Background()

	sendResponse, sendErr := server.SendNotification(ctx, &grpcapi.NotificationRequest{
		NotificationType: grpcapi.NotificationType_EMAIL,
		Recipient:        "user@example.com",
		Subject:          "Subject",
		Message:          "Body",
		ScheduledTime:    timestamppb.New(scheduled),
		Attachments: []*grpcapi.EmailAttachment{
			{Filename: "a.txt", ContentType: "text/plain", Data: []byte("hello")},
		},
	})
	if sendErr != nil {
		testHandle.Fatalf("send notification: %v", sendErr)
	}
	if sendResponse.GetNotificationId() != "notif-one" {
		testHandle.Fatalf("unexpected send response %+v", sendResponse)
	}
	if service.sentRequest.Recipient() != "user@example.com" || len(service.sentRequest.Attachments()) != 1 {
		testHandle.Fatalf("unexpected sent request")
	}

	statusResponse, statusErr := server.GetNotificationStatus(ctx, &grpcapi.GetNotificationStatusRequest{NotificationId: "notif-one"})
	if statusErr != nil || statusResponse.GetNotificationId() != "notif-one" {
		testHandle.Fatalf("status response=%+v err=%v", statusResponse, statusErr)
	}
	if service.statusID != "notif-one" {
		testHandle.Fatalf("expected status id recorded")
	}

	listResponse, listErr := server.ListNotifications(ctx, &grpcapi.ListNotificationsRequest{Statuses: []grpcapi.Status{grpcapi.Status_QUEUED}})
	if listErr != nil {
		testHandle.Fatalf("list notifications: %v", listErr)
	}
	if len(listResponse.GetNotifications()) != 1 || service.listFilters.Statuses[0] != model.StatusQueued {
		testHandle.Fatalf("unexpected list response/filter")
	}
	nilListResponse, nilListErr := server.ListNotifications(ctx, nil)
	if nilListErr != nil || len(nilListResponse.GetNotifications()) != 1 {
		testHandle.Fatalf("nil list response=%+v err=%v", nilListResponse, nilListErr)
	}

	rescheduleResponse, rescheduleErr := server.RescheduleNotification(ctx, &grpcapi.RescheduleNotificationRequest{
		NotificationId: "notif-one",
		ScheduledTime:  timestamppb.New(scheduled),
	})
	if rescheduleErr != nil || rescheduleResponse.GetNotificationId() != "notif-one" {
		testHandle.Fatalf("reschedule response=%+v err=%v", rescheduleResponse, rescheduleErr)
	}
	if service.rescheduleID != "notif-one" || !service.rescheduledFor.Equal(scheduled) {
		testHandle.Fatalf("unexpected reschedule capture")
	}

	cancelResponse, cancelErr := server.CancelNotification(ctx, &grpcapi.CancelNotificationRequest{NotificationId: "notif-one"})
	if cancelErr != nil || cancelResponse.GetNotificationId() != "notif-one" {
		testHandle.Fatalf("cancel response=%+v err=%v", cancelResponse, cancelErr)
	}
	if service.cancelID != "notif-one" {
		testHandle.Fatalf("expected cancel id recorded")
	}
}

func TestNotificationServiceServerValidationAndServiceErrors(testHandle *testing.T) {
	testHandle.Helper()
	serviceErr := errors.New("service failed")
	server := &notificationServiceServer{
		notificationService: &recordingNotificationService{
			err:     serviceErr,
			listErr: serviceErr,
		},
		logger: slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{})),
	}
	ctx := context.Background()

	testCases := []struct {
		name string
		call func() error
		code codes.Code
	}{
		{name: "send unsupported type", call: func() error {
			_, err := server.SendNotification(ctx, &grpcapi.NotificationRequest{NotificationType: grpcapi.NotificationType(99)})
			return err
		}, code: codes.Unknown},
		{name: "send invalid scheduled timestamp", call: func() error {
			_, err := server.SendNotification(ctx, &grpcapi.NotificationRequest{
				NotificationType: grpcapi.NotificationType_EMAIL,
				Recipient:        "user@example.com",
				Subject:          "Subject",
				Message:          "Body",
				ScheduledTime:    &timestamppb.Timestamp{Seconds: math.MaxInt64},
			})
			return err
		}, code: codes.InvalidArgument},
		{name: "send invalid model request", call: func() error {
			_, err := server.SendNotification(ctx, &grpcapi.NotificationRequest{NotificationType: grpcapi.NotificationType_EMAIL})
			return err
		}, code: codes.InvalidArgument},
		{name: "send service error", call: func() error {
			_, err := server.SendNotification(ctx, &grpcapi.NotificationRequest{
				NotificationType: grpcapi.NotificationType_SMS,
				Recipient:        "+15551234567",
				Message:          "Body",
			})
			return err
		}, code: codes.Unknown},
		{name: "send invalid idempotency key", call: func() error {
			_, err := server.SendNotification(ctx, &grpcapi.NotificationRequest{
				NotificationType: grpcapi.NotificationType_SMS,
				Recipient:        "+15551234567",
				Message:          "Body",
				IdempotencyKey:   " job-1",
			})
			return err
		}, code: codes.InvalidArgument},
		{name: "send idempotency conflict", call: func() error {
			conflictServer := &notificationServiceServer{
				notificationService: &recordingNotificationService{err: model.ErrNotificationIdempotencyConflict},
				logger:              slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{})),
			}
			_, err := conflictServer.SendNotification(ctx, &grpcapi.NotificationRequest{
				NotificationType: grpcapi.NotificationType_SMS,
				Recipient:        "+15551234567",
				Message:          "Body",
				IdempotencyKey:   "job-1",
			})
			return err
		}, code: codes.AlreadyExists},
		{name: "status missing id", call: func() error {
			_, err := server.GetNotificationStatus(ctx, &grpcapi.GetNotificationStatusRequest{NotificationId: " "})
			return err
		}, code: codes.InvalidArgument},
		{name: "status service error", call: func() error {
			_, err := server.GetNotificationStatus(ctx, &grpcapi.GetNotificationStatusRequest{NotificationId: "notif"})
			return err
		}, code: codes.Unknown},
		{name: "list service error", call: func() error {
			_, err := server.ListNotifications(ctx, &grpcapi.ListNotificationsRequest{})
			return err
		}, code: codes.Unknown},
		{name: "reschedule missing id", call: func() error {
			_, err := server.RescheduleNotification(ctx, &grpcapi.RescheduleNotificationRequest{ScheduledTime: timestamppb.Now()})
			return err
		}, code: codes.InvalidArgument},
		{name: "reschedule missing time", call: func() error {
			_, err := server.RescheduleNotification(ctx, &grpcapi.RescheduleNotificationRequest{NotificationId: "notif"})
			return err
		}, code: codes.InvalidArgument},
		{name: "reschedule invalid time", call: func() error {
			_, err := server.RescheduleNotification(ctx, &grpcapi.RescheduleNotificationRequest{
				NotificationId: "notif",
				ScheduledTime:  &timestamppb.Timestamp{Seconds: math.MaxInt64},
			})
			return err
		}, code: codes.InvalidArgument},
		{name: "reschedule past time", call: func() error {
			_, err := server.RescheduleNotification(ctx, &grpcapi.RescheduleNotificationRequest{
				NotificationId: "notif",
				ScheduledTime:  timestamppb.New(time.Now().Add(-time.Hour)),
			})
			return err
		}, code: codes.InvalidArgument},
		{name: "reschedule service error", call: func() error {
			_, err := server.RescheduleNotification(ctx, &grpcapi.RescheduleNotificationRequest{
				NotificationId: "notif",
				ScheduledTime:  timestamppb.New(time.Now().Add(time.Hour)),
			})
			return err
		}, code: codes.Unknown},
		{name: "cancel missing id", call: func() error {
			_, err := server.CancelNotification(ctx, &grpcapi.CancelNotificationRequest{NotificationId: " "})
			return err
		}, code: codes.InvalidArgument},
		{name: "cancel service error", call: func() error {
			_, err := server.CancelNotification(ctx, &grpcapi.CancelNotificationRequest{NotificationId: "notif"})
			return err
		}, code: codes.Unknown},
	}
	for _, testCase := range testCases {
		testCase := testCase
		testHandle.Run(testCase.name, func(t *testing.T) {
			err := testCase.call()
			if err == nil {
				t.Fatalf("expected error")
			}
			if testCase.code != codes.Unknown && status.Code(err) != testCase.code {
				t.Fatalf("expected code %s, got %v", testCase.code, err)
			}
		})
	}
}

func TestSMTPPublicSettings(testHandle *testing.T) {
	testHandle.Helper()
	startTLS := smtpPublicSettings(configSMTPSubmission(":2525", ""))
	if startTLS.Port != 2525 || startTLS.SecurityMode != "starttls" {
		testHandle.Fatalf("unexpected starttls settings %+v", startTLS)
	}
	implicitTLS := smtpPublicSettings(configSMTPSubmission("", "127.0.0.1:2465"))
	if implicitTLS.Port != 2465 || implicitTLS.SecurityMode != "ssl" {
		testHandle.Fatalf("unexpected implicit tls settings %+v", implicitTLS)
	}
	caddyTerminated := configSMTPSubmission(":587", "")
	caddyTerminated.PublicPort = 465
	caddyTerminated.PublicSecurityMode = "ssl"
	publicSettings := smtpPublicSettings(caddyTerminated)
	if publicSettings.Port != 465 || publicSettings.SecurityMode != "ssl" {
		testHandle.Fatalf("unexpected caddy-terminated public settings %+v", publicSettings)
	}
	defaultStartTLS := smtpPublicSettings(configSMTPSubmission("bad", ""))
	if defaultStartTLS.Port != 587 {
		testHandle.Fatalf("expected starttls fallback port, got %d", defaultStartTLS.Port)
	}
	defaultImplicitTLS := smtpPublicSettings(configSMTPSubmission("", "bad"))
	if defaultImplicitTLS.Port != 465 {
		testHandle.Fatalf("expected implicit tls fallback port, got %d", defaultImplicitTLS.Port)
	}
	if smtpPortFromAddr(" ", 25) != 25 {
		testHandle.Fatalf("expected blank address fallback")
	}
}

func TestRunServerSuccess(testHandle *testing.T) {
	testHandle.Helper()
	cfg := serverTestConfig()
	state, dependencies := newServerTestDependencies(cfg)

	if exitCode := runServer(nil, dependencies); exitCode != 0 {
		testHandle.Fatalf("expected success exit code, got %d", exitCode)
	}
	if !state.grpcServed {
		testHandle.Fatalf("expected grpc server to be served")
	}
}

func TestRunServerPublishesGRPCReadyEventAfterListenerBind(testHandle *testing.T) {
	testHandle.Helper()
	cfg := serverTestConfig()
	state, dependencies := newServerTestDependencies(cfg)
	var logOutput bytes.Buffer
	dependencies.newLogger = func(string) *slog.Logger {
		return slog.New(slog.NewTextHandler(&logOutput, &slog.HandlerOptions{}))
	}
	dependencies.listen = func(string, string) (net.Listener, error) {
		if strings.Contains(logOutput.String(), "event=pingwin.grpc.ready") {
			testHandle.Fatal("gRPC readiness event was published before the listener bound")
		}
		return fakeListener{}, nil
	}
	dependencies.serveGRPC = func(net.Listener, service.NotificationService, *tenant.Repository, *slog.Logger) error {
		if !strings.Contains(logOutput.String(), "event=pingwin.grpc.ready") {
			testHandle.Fatalf("gRPC readiness event was not published after listener bind:\n%s", logOutput.String())
		}
		state.grpcServed = true
		return nil
	}

	if exitCode := runServer(nil, dependencies); exitCode != 0 {
		testHandle.Fatalf("expected success exit code, got %d", exitCode)
	}
	if !state.grpcServed {
		testHandle.Fatal("expected gRPC server to be served")
	}
}

func TestRunServerDoesNotPublishGRPCReadyEventWhenListenerBindFails(testHandle *testing.T) {
	testHandle.Helper()
	cfg := serverTestConfig()
	_, dependencies := newServerTestDependencies(cfg)
	var logOutput bytes.Buffer
	dependencies.newLogger = func(string) *slog.Logger {
		return slog.New(slog.NewTextHandler(&logOutput, &slog.HandlerOptions{}))
	}
	dependencies.listen = func(string, string) (net.Listener, error) {
		return nil, errors.New("bind failed")
	}

	if exitCode := runServer(nil, dependencies); exitCode != 1 {
		testHandle.Fatalf("expected failure exit code, got %d", exitCode)
	}
	if strings.Contains(logOutput.String(), "event=pingwin.grpc.ready") {
		testHandle.Fatalf("gRPC readiness event was published after listener bind failed:\n%s", logOutput.String())
	}
}

func TestRunServerStartsWebAndSMTPSubmission(testHandle *testing.T) {
	testHandle.Helper()
	cfg := serverTestConfig()
	cfg.WebInterfaceEnabled = true
	cfg.HTTPListenAddr = "127.0.0.1:8080"
	cfg.HTTPTrustedProxies = []string{"127.0.0.1"}
	cfg.TAuthSigningKey = "signing-key"
	cfg.TAuthCookieName = "app_session"
	cfg.SMTPSubmission = config.SMTPSubmissionConfig{
		Enabled:           true,
		Hostname:          "smtp.example.com",
		ListenAddr:        ":587",
		TLSListenAddr:     ":465",
		TLSCertPath:       "cert.pem",
		TLSKeyPath:        "key.pem",
		MaxMessageBytes:   1024,
		MaxRecipients:     2,
		AllowInsecureAuth: true,
	}
	state, dependencies := newServerTestDependencies(cfg)
	state.httpServer.shutdownErr = errors.New("shutdown failed")

	if exitCode := runServer(nil, dependencies); exitCode != 0 {
		testHandle.Fatalf("expected success exit code, got %d", exitCode)
	}
	waitForClosed(testHandle, state.smtpStarter.started)
	waitForClosed(testHandle, state.httpServer.started)
	if !state.tlsLoaded {
		testHandle.Fatalf("expected TLS setup, state=%+v", state)
	}
	if len(state.httpConfig.TrustedProxies) != 1 || state.httpConfig.TrustedProxies[0] != "127.0.0.1" {
		testHandle.Fatalf("expected trusted proxy config to reach HTTP server, got %+v", state.httpConfig.TrustedProxies)
	}
	if !state.httpServer.shutdownCalled {
		testHandle.Fatalf("expected HTTP shutdown")
	}
	if state.smtpConfig.TLSConfig == nil || state.smtpConfig.Relay == nil {
		testHandle.Fatalf("expected SMTP config to include TLS and relay")
	}
	if state.smtpConfig.IdentityUsageRecorder == nil {
		testHandle.Fatal("expected SMTP config to include an identity usage recorder")
	}
	if state.smtpConfig.CommandTimeout != 30*time.Second {
		testHandle.Fatalf("expected SMTP command timeout from operation timeout, got %s", state.smtpConfig.CommandTimeout)
	}
}

func TestRunServerStartsSMTPForwarding(testHandle *testing.T) {
	testHandle.Helper()
	cfg := serverTestConfig()
	cfg.SMTPForwarding = config.SMTPForwardingConfig{
		Enabled:         true,
		Hostname:        "mx.pingwin.mprlab.com",
		ListenAddr:      ":25",
		MaxMessageBytes: 2048,
		MaxRecipients:   3,
		Relay: config.SMTPForwardingRelayConfig{
			Host:     "relay.example.com",
			Port:     587,
			Username: "relay-user",
			Password: "relay-pass",
		},
	}
	state, dependencies := newServerTestDependencies(cfg)

	if exitCode := runServer(nil, dependencies); exitCode != 0 {
		testHandle.Fatalf("expected success exit code, got %d", exitCode)
	}
	waitForClosed(testHandle, state.smtpForwardingStarter.started)
	if state.smtpForwardingConfig.Hostname != "mx.pingwin.mprlab.com" {
		testHandle.Fatalf("unexpected forwarding hostname %s", state.smtpForwardingConfig.Hostname)
	}
	if state.smtpForwardingConfig.CommandTimeout != 30*time.Second {
		testHandle.Fatalf("expected forwarding timeout from operation timeout, got %s", state.smtpForwardingConfig.CommandTimeout)
	}
	if state.smtpForwardingConfig.Forwarder == nil {
		testHandle.Fatalf("expected forwarding config to include forwarder")
	}
	if state.smtpForwardingConfig.RouteResolver == nil {
		testHandle.Fatalf("expected forwarding config to include route resolver")
	}
}

func TestSMTPIdentityForwardingResolver(testHandle *testing.T) {
	testHandle.Helper()
	database := newServerTestDatabase(testHandle)
	if migrateErr := database.AutoMigrate(&smtpidentity.SenderDomain{}, &smtpidentity.Identity{}, &smtpidentity.ForwardRecipient{}); migrateErr != nil {
		testHandle.Fatalf("migrate database: %v", migrateErr)
	}
	if seedErr := database.Create(&smtpidentity.SenderDomain{
		TenantID: testTenantID,
		Domain:   "example.com",
		Status:   smtpidentity.SenderDomainStatusVerified,
	}).Error; seedErr != nil {
		testHandle.Fatalf("seed sender domain: %v", seedErr)
	}
	repository, repoErr := smtpidentity.NewRepository(database, strings.Repeat("a", 64))
	if repoErr != nil {
		testHandle.Fatalf("repository: %v", repoErr)
	}
	address := mustServerAddress(testHandle, "support@example.com")
	owner := mustServerAddress(testHandle, "owner@example.com")
	scope := smtpidentity.AccessScope{TenantID: testTenantID}
	identity, _, createErr := repository.CreateForScope(context.Background(), scope, address, []smtpidentity.Address{owner})
	if createErr != nil {
		testHandle.Fatalf("create identity: %v", createErr)
	}
	resolver := smtpIdentityForwardingResolver{repository: repository}

	route, exists, resolveErr := resolver.Resolve(context.Background(), address)
	if resolveErr != nil || !exists || route.Address().String() != address.String() {
		testHandle.Fatalf("expected route, route=%+v exists=%v err=%v", route, exists, resolveErr)
	}
	if _, exists, resolveErr := resolver.Resolve(context.Background(), mustServerAddress(testHandle, "missing@example.com")); resolveErr != nil || exists {
		testHandle.Fatalf("expected missing route, exists=%v err=%v", exists, resolveErr)
	}

	if dropIndexErr := database.Migrator().DropIndex(&smtpidentity.ForwardRecipient{}, "idx_smtp_forward_identity_email"); dropIndexErr != nil {
		testHandle.Fatalf("drop recipient index: %v", dropIndexErr)
	}
	if seedErr := database.Create(&smtpidentity.ForwardRecipient{
		ID:           "duplicate-recipient",
		IdentityID:   identity.ID,
		EmailAddress: owner.String(),
	}).Error; seedErr != nil {
		testHandle.Fatalf("seed duplicate recipient: %v", seedErr)
	}
	if _, _, resolveErr := resolver.Resolve(context.Background(), address); resolveErr == nil {
		testHandle.Fatalf("expected duplicate forwarding recipient error")
	}
}

func TestRunServerErrorPaths(testHandle *testing.T) {
	testHandle.Helper()
	expectedErr := errors.New("boom")
	testCases := []struct {
		name   string
		args   []string
		config func() config.Config
		mutate func(*serverDependencies)
	}{
		{name: "flag parse", args: []string{"-unknown"}, config: serverTestConfig},
		{name: "config", config: serverTestConfig, mutate: func(deps *serverDependencies) {
			deps.loadConfig = func() (config.Config, error) { return config.Config{}, expectedErr }
		}},
		{name: "database", config: serverTestConfig, mutate: func(deps *serverDependencies) {
			deps.initDB = func(string, *slog.Logger) (*gorm.DB, error) { return nil, expectedErr }
		}},
		{name: "secret keeper", config: serverTestConfig, mutate: func(deps *serverDependencies) {
			deps.newSecretKeeper = func(string) (*tenant.SecretKeeper, error) { return nil, expectedErr }
		}},
		{name: "smtp identity repository", config: serverTestConfig, mutate: func(deps *serverDependencies) {
			deps.newSMTPIdentityRepository = func(*gorm.DB, string) (*smtpidentity.Repository, error) { return nil, expectedErr }
		}},
		{name: "tls load", config: func() config.Config {
			cfg := serverTestConfig()
			cfg.SMTPSubmission.Enabled = true
			cfg.SMTPSubmission.TLSCertPath = "cert.pem"
			cfg.SMTPSubmission.TLSKeyPath = "key.pem"
			return cfg
		}, mutate: func(deps *serverDependencies) {
			deps.loadTLSConfig = func(string, string) (*tls.Config, error) { return nil, expectedErr }
		}},
		{name: "smtp server", config: func() config.Config {
			cfg := serverTestConfig()
			cfg.SMTPSubmission.Enabled = true
			return cfg
		}, mutate: func(deps *serverDependencies) {
			deps.newSMTPSubmissionServer = func(smtpsubmission.Config) (smtpSubmissionStarter, error) { return nil, expectedErr }
		}},
		{name: "smtp forwarding relay", config: func() config.Config {
			cfg := serverTestConfig()
			cfg.SMTPForwarding = config.SMTPForwardingConfig{
				Enabled:         true,
				Hostname:        "mx-forward.example.com",
				ListenAddr:      ":25",
				MaxMessageBytes: 1024,
				MaxRecipients:   10,
			}
			return cfg
		}, mutate: func(deps *serverDependencies) {
			deps.newSMTPForwarder = func(*slog.Logger, config.Config) (smtpforwarding.Forwarder, error) {
				return nil, expectedErr
			}
		}},
		{name: "smtp forwarding server", config: func() config.Config {
			cfg := serverTestConfig()
			cfg.SMTPForwarding = config.SMTPForwardingConfig{
				Enabled:         true,
				Hostname:        "mx-forward.example.com",
				ListenAddr:      ":25",
				MaxMessageBytes: 1024,
				MaxRecipients:   10,
			}
			return cfg
		}, mutate: func(deps *serverDependencies) {
			deps.newSMTPForwardingServer = func(smtpforwarding.Config) (smtpForwardingStarter, error) { return nil, expectedErr }
		}},
		{name: "session validator", config: func() config.Config {
			cfg := serverTestConfig()
			cfg.WebInterfaceEnabled = true
			return cfg
		}, mutate: func(deps *serverDependencies) {
			deps.newSessionValidator = func(sessionvalidator.Config) (httpapi.SessionValidator, error) { return nil, expectedErr }
		}},
		{name: "http server", config: func() config.Config {
			cfg := serverTestConfig()
			cfg.WebInterfaceEnabled = true
			return cfg
		}, mutate: func(deps *serverDependencies) {
			deps.newHTTPServer = func(httpapi.Config) (httpServerRunner, error) { return nil, expectedErr }
		}},
		{name: "listen", config: serverTestConfig, mutate: func(deps *serverDependencies) {
			deps.listen = func(string, string) (net.Listener, error) { return nil, expectedErr }
		}},
		{name: "serve grpc", config: serverTestConfig, mutate: func(deps *serverDependencies) {
			deps.serveGRPC = func(net.Listener, service.NotificationService, *tenant.Repository, *slog.Logger) error {
				return expectedErr
			}
		}},
	}
	for _, testCase := range testCases {
		testCase := testCase
		testHandle.Run(testCase.name, func(t *testing.T) {
			state, dependencies := newServerTestDependencies(testCase.config())
			_ = state
			if testCase.mutate != nil {
				testCase.mutate(&dependencies)
			}
			if exitCode := runServer(testCase.args, dependencies); exitCode != 1 {
				t.Fatalf("expected exit code 1, got %d", exitCode)
			}
		})
	}
}

func TestRunServerHelpAndExitWrapper(testHandle *testing.T) {
	testHandle.Helper()
	state, dependencies := newServerTestDependencies(serverTestConfig())
	exitCodes := make(chan int, 1)
	dependencies.exit = func(code int) {
		exitCodes <- code
	}
	if exitCode := runServer([]string{"-h"}, dependencies); exitCode != 0 {
		testHandle.Fatalf("expected help success, got %d", exitCode)
	}
	dependencies.loadConfig = func() (config.Config, error) {
		return config.Config{}, errors.New("config failed")
	}
	runServerAndExit(nil, dependencies)
	select {
	case code := <-exitCodes:
		if code != 1 {
			testHandle.Fatalf("expected exit code 1, got %d", code)
		}
	case <-time.After(time.Second):
		testHandle.Fatalf("expected exit to be called")
	}
	if state.grpcServed {
		testHandle.Fatalf("grpc should not serve after config failure")
	}
}

func TestServerMainReturnsForHelp(testHandle *testing.T) {
	testHandle.Helper()
	oldArgs := os.Args
	oldStderr := os.Stderr
	readPipe, writePipe, pipeErr := os.Pipe()
	if pipeErr != nil {
		testHandle.Fatalf("create stderr pipe: %v", pipeErr)
	}
	os.Args = []string{"pingwin-server", "-h"}
	os.Stderr = writePipe
	defer func() {
		os.Args = oldArgs
		os.Stderr = oldStderr
		_ = readPipe.Close()
	}()

	main()
	_ = writePipe.Close()
	output, readErr := io.ReadAll(readPipe)
	if readErr != nil {
		testHandle.Fatalf("read stderr: %v", readErr)
	}
	if !strings.Contains(string(output), "Usage of pingwin-server") {
		testHandle.Fatalf("expected help output, got %q", string(output))
	}
}

func TestServerBackgroundStarters(testHandle *testing.T) {
	testHandle.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{}))

	smtpExit := make(chan int, 1)
	smtpStarter := &fakeSMTPStarter{err: errors.New("smtp crashed"), started: make(chan struct{})}
	startSMTPSubmission(context.Background(), logger, smtpStarter, serverTestConfig(), func(code int) {
		smtpExit <- code
	})
	waitForClosed(testHandle, smtpStarter.started)
	select {
	case code := <-smtpExit:
		if code != 1 {
			testHandle.Fatalf("expected smtp exit 1, got %d", code)
		}
	case <-time.After(time.Second):
		testHandle.Fatalf("expected smtp crash exit")
	}

	forwardingExit := make(chan int, 1)
	forwardingStarter := &fakeSMTPForwardingStarter{err: errors.New("smtp forwarding crashed"), started: make(chan struct{})}
	startSMTPForwarding(context.Background(), logger, forwardingStarter, serverTestConfig(), func(code int) {
		forwardingExit <- code
	})
	waitForClosed(testHandle, forwardingStarter.started)
	select {
	case code := <-forwardingExit:
		if code != 1 {
			testHandle.Fatalf("expected smtp forwarding exit 1, got %d", code)
		}
	case <-time.After(time.Second):
		testHandle.Fatalf("expected smtp forwarding crash exit")
	}

	httpExit := make(chan int, 1)
	httpStarter := &fakeHTTPServer{startErr: errors.New("http crashed"), started: make(chan struct{})}
	startHTTPServer(logger, httpStarter, ":8080", func(code int) {
		httpExit <- code
	})
	waitForClosed(testHandle, httpStarter.started)
	select {
	case code := <-httpExit:
		if code != 1 {
			testHandle.Fatalf("expected http exit 1, got %d", code)
		}
	case <-time.After(time.Second):
		testHandle.Fatalf("expected http crash exit")
	}

	closedHTTP := &fakeHTTPServer{startErr: http.ErrServerClosed, started: make(chan struct{})}
	startHTTPServer(logger, closedHTTP, ":8080", func(int) {
		testHandle.Fatalf("server closed should not exit")
	})
	waitForClosed(testHandle, closedHTTP.started)
}

func TestServerDependencyDefaultsAndProductionWrappers(testHandle *testing.T) {
	testHandle.Helper()
	defaulted := withServerDependencyDefaults(serverDependencies{})
	if defaulted.loadConfig == nil || defaulted.newLogger == nil || defaulted.initDB == nil || defaulted.exit == nil {
		testHandle.Fatalf("expected production defaults to be populated")
	}
	if defaulted.newSMTPForwarder == nil || defaulted.newSMTPForwardingServer == nil {
		testHandle.Fatalf("expected SMTP forwarding defaults to be populated")
	}

	production := productionServerDependencies()
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{}))
	upstreamRelay := production.newSMTPRelay(logger, serverTestConfig())
	if _, ok := upstreamRelay.(*smtpsubmission.UpstreamRelay); !ok {
		testHandle.Fatalf("expected upstream relay default, got %T", upstreamRelay)
	}
	directConfig := serverTestConfig()
	directConfig.SMTPSubmission.DeliveryMode = "direct"
	directRelay := production.newSMTPRelay(logger, directConfig)
	if _, ok := directRelay.(*smtpsubmission.DirectMXRelay); !ok {
		testHandle.Fatalf("expected direct relay, got %T", directRelay)
	}
	if _, err := production.newSMTPSubmissionServer(smtpsubmission.Config{}); err == nil {
		testHandle.Fatalf("expected invalid SMTP submission config error")
	}
	forwarder, forwarderErr := production.newSMTPForwarder(logger, serverTestConfig())
	if forwarderErr != nil {
		testHandle.Fatalf("expected production forwarding forwarder, got %v", forwarderErr)
	}
	if forwarder == nil {
		testHandle.Fatalf("expected production forwarding forwarder")
	}
	if _, err := production.newSMTPForwardingServer(smtpforwarding.Config{}); err == nil {
		testHandle.Fatalf("expected invalid SMTP forwarding config error")
	}
	if _, err := production.newSessionValidator(sessionvalidator.Config{}); err == nil {
		testHandle.Fatalf("expected invalid session validator error")
	}
	if _, err := production.newHTTPServer(httpapi.Config{}); err == nil {
		testHandle.Fatalf("expected invalid HTTP server config error")
	}
}

func TestServeGRPCBuildsServer(testHandle *testing.T) {
	testHandle.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{}))
	if err := serveGRPC(fakeListener{}, &recordingNotificationService{}, nil, logger); err == nil {
		testHandle.Fatalf("expected serve error from the closed listener")
	}
}

func newServerTestDatabase(testHandle *testing.T) *gorm.DB {
	testHandle.Helper()
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		testHandle.Fatalf("open database: %v", err)
	}
	databaseHandle, handleErr := database.DB()
	if handleErr != nil {
		testHandle.Fatalf("database handle: %v", handleErr)
	}
	databaseHandle.SetMaxOpenConns(1)
	testHandle.Cleanup(func() {
		if closeErr := databaseHandle.Close(); closeErr != nil {
			testHandle.Errorf("close database: %v", closeErr)
		}
	})
	return database
}

func newCredentialTestRepository(testHandle *testing.T) (*tenant.Repository, string, *gorm.DB) {
	testHandle.Helper()
	database := newServerTestDatabase(testHandle)
	if err := database.AutoMigrate(
		&tenant.Tenant{},
		&tenant.EmailProfile{},
		&tenant.SMSProfile{},
		&tenant.APICredential{},
		&tenant.IdempotencyRecord{},
	); err != nil {
		testHandle.Fatalf("auto migrate: %v", err)
	}
	secretKeeper, err := tenant.NewSecretKeeper(strings.Repeat("a", 64))
	if err != nil {
		testHandle.Fatalf("init secret keeper: %v", err)
	}
	repository := tenant.NewRepository(database, secretKeeper)
	ownerUserID, _ := tenant.NewOwnerUserID("owner-user")
	displayName, _ := tenant.NewDisplayName("Test Tenant")
	emailProfile, _ := tenant.NewEmailProfileInput("smtp.localhost", 587, "smtp-user", "smtp-pass", "admin@example.com")
	credentialID, _ := tenant.NewCredentialID("33333333-3333-4333-8333-333333333333")
	secret := bytes.Repeat([]byte{7}, 32)
	digestBytes := sha256.Sum256(secret)
	credentialDigest, _ := tenant.NewCredentialDigest(digestBytes[:])
	requestDigest, _ := tenant.NewRequestDigest(bytes.Repeat([]byte{8}, 32))
	result, createErr := repository.Create(context.Background(), tenant.CreateInput{
		OwnerUserID: ownerUserID, DisplayName: displayName, EmailProfile: emailProfile,
		CredentialID: credentialID, CredentialDigest: credentialDigest,
	}, "server-test-create", requestDigest)
	if createErr != nil {
		testHandle.Fatalf("create tenant: %v", createErr)
	}
	if updateErr := database.Model(&tenant.Tenant{}).Where(&tenant.Tenant{ID: result.Resource.ID}).Update("id", testTenantID).Error; updateErr != nil {
		testHandle.Fatalf("set deterministic tenant id: %v", updateErr)
	}
	if updateErr := database.Model(&tenant.EmailProfile{}).Where(&tenant.EmailProfile{TenantID: result.Resource.ID}).Update("tenant_id", testTenantID).Error; updateErr != nil {
		testHandle.Fatalf("set email tenant id: %v", updateErr)
	}
	if updateErr := database.Model(&tenant.APICredential{}).Where(&tenant.APICredential{TenantID: result.Resource.ID}).Update("tenant_id", testTenantID).Error; updateErr != nil {
		testHandle.Fatalf("set credential tenant id: %v", updateErr)
	}
	rawAPIKey := "pgn_1_" + credentialID.String() + "_" + base64.RawURLEncoding.EncodeToString(secret)
	return repository, rawAPIKey, database
}

type recordingNotificationService struct {
	response       model.NotificationResponse
	listResponses  []model.NotificationResponse
	err            error
	listErr        error
	sentRequest    model.NotificationRequest
	statusID       string
	listFilters    model.NotificationListFilters
	rescheduleID   string
	rescheduledFor time.Time
	cancelID       string
}

func (service *recordingNotificationService) SendNotification(_ context.Context, request model.NotificationRequest) (model.NotificationResponse, error) {
	service.sentRequest = request
	if service.err != nil {
		return model.NotificationResponse{}, service.err
	}
	return service.response, nil
}

func (service *recordingNotificationService) GetNotificationStatus(_ context.Context, notificationID string) (model.NotificationResponse, error) {
	service.statusID = notificationID
	if service.err != nil {
		return model.NotificationResponse{}, service.err
	}
	return service.response, nil
}

func (service *recordingNotificationService) ListNotifications(_ context.Context, filters model.NotificationListFilters) ([]model.NotificationResponse, error) {
	service.listFilters = filters
	if service.listErr != nil {
		return nil, service.listErr
	}
	return service.listResponses, nil
}

func (service *recordingNotificationService) ListNotificationsPage(_ context.Context, filters model.NotificationListFilters, _ model.NotificationListPageRequest) (model.NotificationListResponsePage, error) {
	service.listFilters = filters
	if service.listErr != nil {
		return model.NotificationListResponsePage{}, service.listErr
	}
	return model.NotificationListResponsePage{Notifications: service.listResponses}, nil
}

func (service *recordingNotificationService) ListNotificationsAll(_ context.Context, filters model.NotificationListFilters) ([]model.NotificationResponse, error) {
	service.listFilters = filters
	if service.listErr != nil {
		return nil, service.listErr
	}
	return service.listResponses, nil
}

func (service *recordingNotificationService) RescheduleNotification(_ context.Context, notificationID string, scheduledFor time.Time) (model.NotificationResponse, error) {
	service.rescheduleID = notificationID
	service.rescheduledFor = scheduledFor
	if service.err != nil {
		return model.NotificationResponse{}, service.err
	}
	return service.response, nil
}

func (service *recordingNotificationService) CancelNotification(_ context.Context, notificationID string) (model.NotificationResponse, error) {
	service.cancelID = notificationID
	if service.err != nil {
		return model.NotificationResponse{}, service.err
	}
	return service.response, nil
}

func (service *recordingNotificationService) StartRetryWorker(context.Context) {}

func configSMTPSubmission(listenAddr string, tlsListenAddr string) config.SMTPSubmissionConfig {
	return config.SMTPSubmissionConfig{
		Hostname:      "smtp.example.com",
		ListenAddr:    listenAddr,
		TLSListenAddr: tlsListenAddr,
	}
}

type serverTestState struct {
	tlsLoaded             bool
	grpcServed            bool
	smtpConfig            smtpsubmission.Config
	smtpForwardingConfig  smtpforwarding.Config
	httpConfig            httpapi.Config
	smtpStarter           *fakeSMTPStarter
	smtpForwardingStarter *fakeSMTPForwardingStarter
	httpServer            *fakeHTTPServer
}

func serverTestConfig() config.Config {
	return config.Config{
		DatabasePath:         "pingwin.db",
		LogLevel:             "INFO",
		MaxRetries:           3,
		RetryIntervalSec:     60,
		MasterEncryptionKey:  strings.Repeat("a", 64),
		ConnectionTimeoutSec: 5,
		OperationTimeoutSec:  30,
		SMTPSubmission: config.SMTPSubmissionConfig{
			Hostname:        "smtp.example.com",
			ListenAddr:      ":587",
			MaxMessageBytes: 1024,
			MaxRecipients:   1,
		},
	}
}

func newServerTestDependencies(cfg config.Config) (*serverTestState, serverDependencies) {
	state := &serverTestState{
		smtpStarter:           &fakeSMTPStarter{started: make(chan struct{})},
		smtpForwardingStarter: &fakeSMTPForwardingStarter{started: make(chan struct{})},
		httpServer:            &fakeHTTPServer{startErr: http.ErrServerClosed, started: make(chan struct{})},
	}
	dependencies := serverDependencies{
		loadConfig: func() (config.Config, error) {
			return cfg, nil
		},
		newLogger: func(string) *slog.Logger {
			return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{}))
		},
		initDB: func(string, *slog.Logger) (*gorm.DB, error) {
			return nil, nil
		},
		newSecretKeeper: func(string) (*tenant.SecretKeeper, error) {
			return &tenant.SecretKeeper{}, nil
		},
		newTenantRepository: func(*gorm.DB, *tenant.SecretKeeper) *tenant.Repository {
			return nil
		},
		newSMTPIdentityRepository: func(*gorm.DB, string) (*smtpidentity.Repository, error) {
			return &smtpidentity.Repository{}, nil
		},
		newSMTPIdentityService: func(repository *smtpidentity.Repository, settings smtpidentity.PublicSettings) *smtpidentity.Service {
			return smtpidentity.NewService(repository, settings)
		},
		newNotificationService: func(*gorm.DB, *slog.Logger, config.Config, *tenant.Repository) service.NotificationService {
			return &recordingNotificationService{}
		},
		loadTLSConfig: func(string, string) (*tls.Config, error) {
			state.tlsLoaded = true
			return &tls.Config{MinVersion: tls.VersionTLS12}, nil
		},
		newSMTPRelay: func(*slog.Logger, config.Config) smtpsubmission.RawRelay {
			return noopRawRelay{}
		},
		newSMTPSubmissionServer: func(smtpConfig smtpsubmission.Config) (smtpSubmissionStarter, error) {
			state.smtpConfig = smtpConfig
			return state.smtpStarter, nil
		},
		newSMTPForwarder: func(*slog.Logger, config.Config) (smtpforwarding.Forwarder, error) {
			return noopForwarder{}, nil
		},
		newSMTPForwardingServer: func(smtpConfig smtpforwarding.Config) (smtpForwardingStarter, error) {
			state.smtpForwardingConfig = smtpConfig
			return state.smtpForwardingStarter, nil
		},
		newSessionValidator: func(sessionvalidator.Config) (httpapi.SessionValidator, error) {
			return fakeSessionValidator{}, nil
		},
		newHTTPServer: func(httpConfig httpapi.Config) (httpServerRunner, error) {
			state.httpConfig = httpConfig
			return state.httpServer, nil
		},
		listen: func(string, string) (net.Listener, error) {
			return fakeListener{}, nil
		},
		serveGRPC: func(listener net.Listener, svc service.NotificationService, repo *tenant.Repository, logger *slog.Logger) error {
			_ = listener
			_ = svc
			_ = repo
			_ = logger
			state.grpcServed = true
			return nil
		},
		exit: func(int) {},
	}
	return state, dependencies
}

type fakeSMTPStarter struct {
	err     error
	started chan struct{}
}

func (starter *fakeSMTPStarter) Start(context.Context) error {
	close(starter.started)
	return starter.err
}

type fakeSMTPForwardingStarter struct {
	err     error
	started chan struct{}
}

func (starter *fakeSMTPForwardingStarter) Start(context.Context) error {
	close(starter.started)
	return starter.err
}

type fakeHTTPServer struct {
	startErr       error
	shutdownErr    error
	started        chan struct{}
	shutdownCalled bool
}

func (server *fakeHTTPServer) Start() error {
	close(server.started)
	return server.startErr
}

func (server *fakeHTTPServer) Shutdown(context.Context) error {
	server.shutdownCalled = true
	return server.shutdownErr
}

type noopRawRelay struct{}

func (noopRawRelay) Relay(context.Context, smtpsubmission.RawMessage) error {
	return nil
}

type noopForwarder struct{}

func (noopForwarder) Forward(context.Context, smtpforwarding.Route, smtpforwarding.Message) error {
	return nil
}

type fakeSessionValidator struct{}

func (fakeSessionValidator) ValidateRequest(*http.Request) (*sessionvalidator.Claims, error) {
	return &sessionvalidator.Claims{UserEmail: "user@example.com"}, nil
}

type fakeListener struct{}

func (fakeListener) Accept() (net.Conn, error) {
	return nil, errors.New("listener closed")
}

func (fakeListener) Close() error {
	return nil
}

func (fakeListener) Addr() net.Addr {
	return fakeAddr("127.0.0.1:0")
}

type fakeAddr string

func (addr fakeAddr) Network() string { return "tcp" }
func (addr fakeAddr) String() string  { return string(addr) }

func waitForClosed(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for goroutine")
	}
}

func mustServerAddress(testHandle *testing.T, rawAddress string) smtpidentity.Address {
	testHandle.Helper()
	address, addressErr := smtpidentity.NewAddress(rawAddress)
	if addressErr != nil {
		testHandle.Fatalf("address %s: %v", rawAddress, addressErr)
	}
	return address
}
