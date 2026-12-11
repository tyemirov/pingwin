package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/tyemirov/pingwin/internal/model"
	"gorm.io/gorm"
)

type reentrantEmailSender struct {
	callCount int
	onSend    func()
}

func (sender *reentrantEmailSender) SendEmail(context.Context, string, string, string, []model.EmailAttachment) error {
	sender.callCount++
	if sender.onSend != nil {
		onSend := sender.onSend
		sender.onSend = nil
		onSend()
	}
	return nil
}

func newIdempotencyTestService(database *gorm.DB, sender EmailSender) *notificationServiceImpl {
	return &notificationServiceImpl{
		database:           database,
		logger:             slog.New(slog.NewTextHandler(io.Discard, nil)),
		defaultEmailSender: sender,
		defaultSmsSender:   &stubSmsSender{},
		maxRetries:         3,
		retryIntervalSec:   1,
	}
}

func keyedEmailRequest(t *testing.T, message string, idempotencyKey string) model.NotificationRequest {
	t.Helper()
	request, err := model.NewNotificationRequest(model.NotificationEmail, "user@example.com", "Report ready", message, nil, nil)
	if err != nil {
		t.Fatalf("request error: %v", err)
	}
	keyed, err := request.WithIdempotencyKey(idempotencyKey)
	if err != nil {
		t.Fatalf("idempotency key error: %v", err)
	}
	return keyed
}

func TestSendNotificationReplaysLostResponseWithoutSecondSend(t *testing.T) {
	database := openIsolatedDatabase(t)
	sender := &reentrantEmailSender{}
	first, err := newIdempotencyTestService(database, sender).SendNotification(tenantContext(), keyedEmailRequest(t, "body", "job-1"))
	if err != nil {
		t.Fatalf("first send error: %v", err)
	}
	if first.Status != model.StatusSent || first.ScheduledFor != nil {
		t.Fatalf("expected sent immediate notification, got status %s scheduled %v", first.Status, first.ScheduledFor)
	}

	restarted := newIdempotencyTestService(database, sender)
	replayed, err := restarted.SendNotification(tenantContext(), keyedEmailRequest(t, "body", "job-1"))
	if err != nil {
		t.Fatalf("replay error: %v", err)
	}
	if sender.callCount != 1 {
		t.Fatalf("expected one email, got %d", sender.callCount)
	}
	if replayed.NotificationID != first.NotificationID || replayed.Status != model.StatusSent {
		t.Fatalf("expected replay of %s, got %s (%s)", first.NotificationID, replayed.NotificationID, replayed.Status)
	}
}

func TestSendNotificationRejectsKeyReuseWithDifferentRequest(t *testing.T) {
	database := openIsolatedDatabase(t)
	sender := &reentrantEmailSender{}
	serviceInstance := newIdempotencyTestService(database, sender)
	if _, err := serviceInstance.SendNotification(tenantContext(), keyedEmailRequest(t, "body", "job-1")); err != nil {
		t.Fatalf("first send error: %v", err)
	}
	_, err := serviceInstance.SendNotification(tenantContext(), keyedEmailRequest(t, "changed body", "job-1"))
	if !errors.Is(err, model.ErrNotificationIdempotencyConflict) {
		t.Fatalf("expected idempotency conflict, got %v", err)
	}
	if sender.callCount != 1 {
		t.Fatalf("expected one email, got %d", sender.callCount)
	}
}

func TestSendNotificationReservesKeyBeforeDispatch(t *testing.T) {
	database := openIsolatedDatabase(t)
	sender := &reentrantEmailSender{}
	serviceInstance := newIdempotencyTestService(database, sender)
	var concurrent model.NotificationResponse
	var concurrentErr error
	var pendingJobCount int
	sender.onSend = func() {
		concurrent, concurrentErr = serviceInstance.SendNotification(tenantContext(), keyedEmailRequest(t, "body", "job-1"))
		jobs, err := newNotificationRetryStore(database).PendingJobs(context.Background(), 3, time.Now().UTC())
		if err != nil {
			t.Fatalf("pending jobs error: %v", err)
		}
		pendingJobCount = len(jobs)
	}

	first, err := serviceInstance.SendNotification(tenantContext(), keyedEmailRequest(t, "body", "job-1"))
	if err != nil {
		t.Fatalf("first send error: %v", err)
	}
	if concurrentErr != nil {
		t.Fatalf("concurrent send error: %v", concurrentErr)
	}
	if sender.callCount != 1 {
		t.Fatalf("expected one email, got %d", sender.callCount)
	}
	if concurrent.NotificationID != first.NotificationID || concurrent.Status != model.StatusQueued {
		t.Fatalf("expected in-flight replay of %s, got %s (%s)", first.NotificationID, concurrent.NotificationID, concurrent.Status)
	}
	if pendingJobCount != 0 {
		t.Fatalf("expected retry worker to skip the in-flight row, got %d jobs", pendingJobCount)
	}
}

func TestSendNotificationWithoutKeySendsEachRequest(t *testing.T) {
	database := openIsolatedDatabase(t)
	sender := &reentrantEmailSender{}
	serviceInstance := newIdempotencyTestService(database, sender)
	for range 2 {
		if _, err := serviceInstance.SendNotification(tenantContext(), keyedEmailRequest(t, "body", "")); err != nil {
			t.Fatalf("send error: %v", err)
		}
	}
	if sender.callCount != 2 {
		t.Fatalf("expected two emails, got %d", sender.callCount)
	}
}

func TestSendNotificationReportsStorageFailures(t *testing.T) {
	database := openIsolatedDatabase(t)
	sender := &reentrantEmailSender{onSend: func() {
		if err := database.Migrator().DropTable(&model.NotificationAttachment{}, &model.Notification{}); err != nil {
			t.Fatalf("schema removal error: %v", err)
		}
	}}
	serviceInstance := newIdempotencyTestService(database, sender)
	if _, err := serviceInstance.SendNotification(tenantContext(), keyedEmailRequest(t, "body", "job-1")); err == nil {
		t.Fatalf("expected dispatch result storage error")
	}
	if _, err := serviceInstance.SendNotification(tenantContext(), keyedEmailRequest(t, "body", "job-2")); err == nil {
		t.Fatalf("expected reservation storage error")
	}
	if sender.callCount != 1 {
		t.Fatalf("expected one email, got %d", sender.callCount)
	}
}
