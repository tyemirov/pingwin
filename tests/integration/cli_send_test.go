//go:build integration

package integrationtest

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tyemirov/pingwin/pkg/grpcapi"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

type recordingNotificationServer struct {
	grpcapi.UnimplementedNotificationServiceServer
	lastRequest  *grpcapi.NotificationRequest
	lastMetadata metadata.MD
}

func TestIntegrationNotificationServiceUsesPingwinNamespace(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := grpc.NewServer()
	grpcapi.RegisterNotificationServiceServer(server, &recordingNotificationServer{})
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	connection, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("connect to notification service: %v", err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	response := new(grpcapi.NotificationResponse)
	if err := connection.Invoke(ctx, "/pingwin.NotificationService/SendNotification", &grpcapi.NotificationRequest{}, response); err != nil {
		t.Fatalf("invoke Pingwin notification service: %v", err)
	}
	if response.GetNotificationId() != "test-id" {
		t.Fatalf("unexpected notification response: %v", response)
	}
}

func (s *recordingNotificationServer) SendNotification(ctx context.Context, req *grpcapi.NotificationRequest) (*grpcapi.NotificationResponse, error) {
	s.lastRequest = req
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		s.lastMetadata = md
	}
	return &grpcapi.NotificationResponse{
		NotificationId: "test-id",
		Status:         grpcapi.Status_SENT,
	}, nil
}

func TestIntegrationCLISendUsesFlagsAndToAlias(t *testing.T) {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	grpcServer := grpc.NewServer()
	t.Cleanup(grpcServer.Stop)

	recorder := &recordingNotificationServer{}
	grpcapi.RegisterNotificationServiceServer(grpcServer, recorder)

	go grpcServer.Serve(listener)

	cliBinary := buildCLIBinary(t)

	cmd := exec.Command(
		cliBinary,
		"send",
		"--transport", "plaintext",
		"--grpc-server-addr", listener.Addr().String(),
		"--api-key", "api-key-123",
		"--type", "email",
		"--to", "user@example.com",
		"--subject", "Hello",
		"--message", "World",
	)
	output, runErr := cmd.CombinedOutput()
	if runErr != nil {
		t.Fatalf("expected CLI to succeed: %v\n%s", runErr, string(output))
	}
	if !strings.Contains(string(output), "Notification test-id sent") {
		t.Fatalf("unexpected CLI output:\n%s", string(output))
	}

	deadline := time.Now().Add(2 * time.Second)
	for recorder.lastRequest == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if recorder.lastRequest == nil {
		t.Fatalf("expected gRPC request to be recorded")
	}
	if got := recorder.lastRequest.GetRecipient(); got != "user@example.com" {
		t.Fatalf("expected recipient user@example.com, got %q", got)
	}
	if got := recorder.lastRequest.GetSubject(); got != "Hello" {
		t.Fatalf("expected subject Hello, got %q", got)
	}
	if got := recorder.lastRequest.GetMessage(); got != "World" {
		t.Fatalf("expected message World, got %q", got)
	}

	if got := recorder.lastMetadata.Get("authorization"); len(got) == 0 || got[0] != "Bearer api-key-123" {
		t.Fatalf("expected authorization metadata, got %v", got)
	}
	if got := recorder.lastMetadata.Get("x-tenant-id"); len(got) != 0 {
		t.Fatalf("expected no caller tenant metadata, got %v", got)
	}
}

func TestIntegrationCLISendUsesExplicitFlags(t *testing.T) {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	grpcServer := grpc.NewServer()
	t.Cleanup(grpcServer.Stop)

	recorder := &recordingNotificationServer{}
	grpcapi.RegisterNotificationServiceServer(grpcServer, recorder)

	go grpcServer.Serve(listener)

	cliBinary := buildCLIBinary(t)

	cmd := exec.Command(
		cliBinary,
		"send",
		"--transport", "plaintext",
		"--grpc-server-addr", listener.Addr().String(),
		"--api-key", "api-key-456",
		"--type", "sms",
		"--recipient", "+15551234567",
		"--message", "OTP",
	)

	output, runErr := cmd.CombinedOutput()
	if runErr != nil {
		t.Fatalf("expected CLI to succeed: %v\n%s", runErr, string(output))
	}
	if recorder.lastRequest == nil {
		t.Fatalf("expected gRPC request to be recorded")
	}
	if got := recorder.lastRequest.GetNotificationType(); got != grpcapi.NotificationType_SMS {
		t.Fatalf("expected sms type, got %v", got)
	}
}

func TestIntegrationCLISendRejectsAttachmentsForSMS(t *testing.T) {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	grpcServer := grpc.NewServer()
	t.Cleanup(grpcServer.Stop)

	recorder := &recordingNotificationServer{}
	grpcapi.RegisterNotificationServiceServer(grpcServer, recorder)

	go grpcServer.Serve(listener)

	attachmentPath := filepath.Join(t.TempDir(), "hello.txt")
	if err := os.WriteFile(attachmentPath, []byte("hello"), 0o600); err != nil {
		t.Fatalf("write attachment: %v", err)
	}

	cliBinary := buildCLIBinary(t)

	cmd := exec.Command(
		cliBinary,
		"send",
		"--transport", "plaintext",
		"--grpc-server-addr", listener.Addr().String(),
		"--api-key", "api-key-123",
		"--type", "sms",
		"--recipient", "+15551234567",
		"--message", "OTP",
		"--attachment", attachmentPath,
	)
	output, runErr := cmd.CombinedOutput()
	if runErr == nil {
		t.Fatalf("expected CLI to fail; output:\n%s", string(output))
	}
	if !strings.Contains(string(output), "attachments are only supported for email") {
		t.Fatalf("unexpected output:\n%s", string(output))
	}
	if recorder.lastRequest != nil {
		t.Fatalf("expected gRPC request to be skipped on validation failure")
	}
}

func TestIntegrationCLISendRequiresSubjectForEmail(t *testing.T) {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	grpcServer := grpc.NewServer()
	t.Cleanup(grpcServer.Stop)

	recorder := &recordingNotificationServer{}
	grpcapi.RegisterNotificationServiceServer(grpcServer, recorder)

	go grpcServer.Serve(listener)

	cliBinary := buildCLIBinary(t)

	cmd := exec.Command(
		cliBinary,
		"send",
		"--transport", "plaintext",
		"--grpc-server-addr", listener.Addr().String(),
		"--api-key", "api-key-123",
		"--type", "email",
		"--recipient", "user@example.com",
		"--message", "Body",
	)
	output, runErr := cmd.CombinedOutput()
	if runErr == nil {
		t.Fatalf("expected CLI to fail; output:\n%s", string(output))
	}
	if !strings.Contains(string(output), "subject is required") {
		t.Fatalf("unexpected output:\n%s", string(output))
	}
	if recorder.lastRequest != nil {
		t.Fatalf("expected gRPC request to be skipped on validation failure")
	}
}

func buildCLIBinary(t *testing.T) string {
	t.Helper()

	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}

	repositoryRoot := filepath.Dir(filepath.Dir(workingDirectory))
	temporaryBinaryDirectory := t.TempDir()
	temporaryBinaryPath := filepath.Join(temporaryBinaryDirectory, "pingwin-cli")

	buildCommand := exec.Command("go", "build", "-o", temporaryBinaryPath, "./cmd/client")
	buildCommand.Dir = repositoryRoot
	commandOutput, buildErr := buildCommand.CombinedOutput()
	if buildErr != nil {
		t.Fatalf("go build failed: %v\n%s", buildErr, string(commandOutput))
	}

	return temporaryBinaryPath
}
