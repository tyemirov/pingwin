package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/tyemirov/pingwin/internal/config"
	"github.com/tyemirov/pingwin/internal/model"
	"github.com/tyemirov/pingwin/internal/tenant"
	"github.com/tyemirov/utils/scheduler"
	"gorm.io/gorm"
)

// NotificationService defines the external interface for processing notifications.
type NotificationService interface {
	// SendNotification immediately dispatches the notification and stores it.
	SendNotification(ctx context.Context, request model.NotificationRequest) (model.NotificationResponse, error)
	// GetNotificationStatus retrieves the stored notification status.
	GetNotificationStatus(ctx context.Context, notificationID string) (model.NotificationResponse, error)
	// ListNotifications returns stored notifications honoring the provided filters.
	ListNotifications(ctx context.Context, filters model.NotificationListFilters) ([]model.NotificationResponse, error)
	// ListNotificationsPage returns a paginated set of stored notifications.
	ListNotificationsPage(ctx context.Context, filters model.NotificationListFilters, pageRequest model.NotificationListPageRequest) (model.NotificationListResponsePage, error)
	// ListNotificationsAll returns notifications across all tenants.
	ListNotificationsAll(ctx context.Context, filters model.NotificationListFilters) ([]model.NotificationResponse, error)
	// RescheduleNotification updates the scheduled send time for a queued notification.
	RescheduleNotification(ctx context.Context, notificationID string, scheduledFor time.Time) (model.NotificationResponse, error)
	// CancelNotification transitions a queued notification to cancelled so workers skip it.
	CancelNotification(ctx context.Context, notificationID string) (model.NotificationResponse, error)
	// StartRetryWorker begins a background worker that processes retries with exponential backoff.
	StartRetryWorker(ctx context.Context)
}

// immediateDispatchLease bounds how long an in-flight immediate send holds its row
// before the retry worker may treat it as unsent.
const immediateDispatchLease = 5 * time.Minute

var (
	ErrSMSDisabled             = errors.New("sms delivery disabled: missing Twilio credentials")
	ErrNotificationNotEditable = errors.New("notification must be queued before editing")
	ErrMissingTenantContext    = errors.New("tenant context missing")
)

type notificationServiceImpl struct {
	database           *gorm.DB
	logger             *slog.Logger
	tenantRepo         tenantRuntimeResolver
	config             config.Config
	defaultEmailSender EmailSender
	defaultSmsSender   SmsSender
	maxRetries         int
	retryIntervalSec   int
}

type tenantRuntimeResolver interface {
	ResolveByID(context.Context, string) (tenant.RuntimeConfig, error)
}

// NewNotificationService creates a NotificationService backed by SMTP/Twilio senders.
func NewNotificationService(db *gorm.DB, logger *slog.Logger, cfg config.Config, tenantRepo *tenant.Repository) NotificationService {
	return NewNotificationServiceWithSenders(db, logger, cfg, tenantRepo, nil, nil)
}

// NewNotificationServiceWithSenders allows callers to provide custom senders.
func NewNotificationServiceWithSenders(
	db *gorm.DB,
	logger *slog.Logger,
	cfg config.Config,
	tenantRepo *tenant.Repository,
	emailSender EmailSender,
	smsSender SmsSender,
) NotificationService {
	var runtimeResolver tenantRuntimeResolver
	if tenantRepo != nil {
		runtimeResolver = tenantRepo
	}
	return &notificationServiceImpl{
		database:           db,
		logger:             logger,
		tenantRepo:         runtimeResolver,
		config:             cfg,
		defaultEmailSender: emailSender,
		defaultSmsSender:   smsSender,
		maxRetries:         cfg.MaxRetries,
		retryIntervalSec:   cfg.RetryIntervalSec,
	}
}

func (serviceInstance *notificationServiceImpl) SendNotification(ctx context.Context, request model.NotificationRequest) (model.NotificationResponse, error) {
	runtimeCfg, err := serviceInstance.requireTenant(ctx)
	if err != nil {
		return model.NotificationResponse{}, err
	}
	currentTime := time.Now().UTC()
	requestedSchedule := request.ScheduledFor()
	shouldAttemptImmediateSend := requestedSchedule == nil || !requestedSchedule.After(currentTime)

	notificationID := fmt.Sprintf("notif-%d", time.Now().UnixNano())
	newNotification := model.NewNotification(notificationID, runtimeCfg.Tenant.ID, request)

	var emailSender EmailSender
	var smsSender SmsSender
	if shouldAttemptImmediateSend {
		switch newNotification.NotificationType {
		case model.NotificationEmail:
			emailSender, err = serviceInstance.emailSenderForTenant(runtimeCfg)
			if err != nil {
				serviceInstance.logger.Error("Email sender unavailable", "tenant_id", runtimeCfg.Tenant.ID, "error", err)
				return model.NotificationResponse{}, err
			}
		case model.NotificationSMS:
			smsSender, err = serviceInstance.smsSenderForTenant(runtimeCfg)
			if err != nil {
				serviceInstance.logger.Warn("SMS sender unavailable", "tenant_id", runtimeCfg.Tenant.ID, "error", err)
				return model.NotificationResponse{}, err
			}
		}
		// Keep the reserved row away from the retry worker until this dispatch records its result.
		dispatchLease := currentTime.Add(immediateDispatchLease)
		newNotification.ScheduledFor = &dispatchLease
	}

	if err := model.CreateNotification(ctx, serviceInstance.database, &newNotification); err != nil {
		if request.IdempotencyKey() != "" {
			existing, lookupErr := model.GetNotificationByIdempotencyKey(ctx, serviceInstance.database, runtimeCfg.Tenant.ID, request.IdempotencyKey())
			if lookupErr == nil {
				return serviceInstance.replayIdempotentNotification(*existing, newNotification.RequestDigest)
			}
		}
		serviceInstance.logger.Error("Failed to store notification", "error", err)
		return model.NotificationResponse{}, err
	}

	if shouldAttemptImmediateSend {
		var dispatchError error
		switch newNotification.NotificationType {
		case model.NotificationEmail:
			// When using SMTP no provider message ID is returned.
			dispatchError = emailSender.SendEmail(ctx, request.Recipient(), request.Subject(), request.Message(), request.Attachments())
		case model.NotificationSMS:
			newNotification.ProviderMessageID, dispatchError = smsSender.SendSms(ctx, request.Recipient(), request.Message())
		}
		newNotification.Status = model.StatusSent
		if dispatchError != nil {
			serviceInstance.logger.Error("Immediate dispatch failed", "error", dispatchError)
			newNotification.Status = model.StatusErrored
		}
		newNotification.ScheduledFor = requestedSchedule
		newNotification.LastAttemptedAt = currentTime
		newNotification.UpdatedAt = time.Now().UTC()
		if err := model.SaveNotification(ctx, serviceInstance.database, &newNotification); err != nil {
			serviceInstance.logger.Error("Failed to store notification dispatch result", "error", err)
			return model.NotificationResponse{}, err
		}
	}
	serviceInstance.logger.Info(
		"notification_persisted",
		"notification_id", newNotification.NotificationID,
		"notification_type", newNotification.NotificationType,
		"status", newNotification.Status,
	)
	return model.NewNotificationResponse(newNotification), nil
}

func (serviceInstance *notificationServiceImpl) replayIdempotentNotification(existing model.Notification, requestDigest string) (model.NotificationResponse, error) {
	if existing.RequestDigest != requestDigest {
		return model.NotificationResponse{}, model.ErrNotificationIdempotencyConflict
	}
	serviceInstance.logger.Info(
		"notification_idempotent_replay",
		"notification_id", existing.NotificationID,
		"status", existing.Status,
	)
	return model.NewNotificationResponse(existing), nil
}

func (serviceInstance *notificationServiceImpl) GetNotificationStatus(ctx context.Context, notificationID string) (model.NotificationResponse, error) {
	runtimeCfg, err := serviceInstance.requireTenant(ctx)
	if err != nil {
		return model.NotificationResponse{}, err
	}
	notificationRecord, retrievalError := model.MustGetNotificationByID(ctx, serviceInstance.database, runtimeCfg.Tenant.ID, notificationID)
	if retrievalError != nil {
		serviceInstance.logger.Error("Failed to retrieve notification", "error", retrievalError)
		return model.NotificationResponse{}, retrievalError
	}
	return model.NewNotificationResponse(*notificationRecord), nil
}

func (serviceInstance *notificationServiceImpl) ListNotifications(ctx context.Context, filters model.NotificationListFilters) ([]model.NotificationResponse, error) {
	runtimeCfg, err := serviceInstance.requireTenant(ctx)
	if err != nil {
		return nil, err
	}
	records, err := model.ListNotifications(ctx, serviceInstance.database, runtimeCfg.Tenant.ID, filters)
	if err != nil {
		serviceInstance.logger.Error("Failed to list notifications", "error", err)
		return nil, err
	}
	responses := make([]model.NotificationResponse, 0, len(records))
	for _, record := range records {
		responses = append(responses, model.NewNotificationResponse(record))
	}
	return responses, nil
}

func (serviceInstance *notificationServiceImpl) ListNotificationsPage(ctx context.Context, filters model.NotificationListFilters, pageRequest model.NotificationListPageRequest) (model.NotificationListResponsePage, error) {
	runtimeCfg, err := serviceInstance.requireTenant(ctx)
	if err != nil {
		return model.NotificationListResponsePage{}, err
	}
	page, err := model.ListNotificationsPage(ctx, serviceInstance.database, runtimeCfg.Tenant.ID, filters, pageRequest)
	if err != nil {
		serviceInstance.logger.Error("Failed to list notifications", "error", err)
		return model.NotificationListResponsePage{}, err
	}
	responses := make([]model.NotificationResponse, 0, len(page.Notifications))
	for _, record := range page.Notifications {
		responses = append(responses, model.NewNotificationResponse(record))
	}
	return model.NotificationListResponsePage{
		Notifications: responses,
		NextCursor:    page.NextCursor,
	}, nil
}

func (serviceInstance *notificationServiceImpl) ListNotificationsAll(ctx context.Context, filters model.NotificationListFilters) ([]model.NotificationResponse, error) {
	records, err := model.ListNotificationsAll(ctx, serviceInstance.database, filters)
	if err != nil {
		serviceInstance.logger.Error("Failed to list notifications", "error", err)
		return nil, err
	}
	responses := make([]model.NotificationResponse, 0, len(records))
	for _, record := range records {
		responses = append(responses, model.NewNotificationResponse(record))
	}
	return responses, nil
}

func (serviceInstance *notificationServiceImpl) RescheduleNotification(ctx context.Context, notificationID string, scheduledFor time.Time) (model.NotificationResponse, error) {
	runtimeCfg, err := serviceInstance.requireTenant(ctx)
	if err != nil {
		return model.NotificationResponse{}, err
	}
	normalizedSchedule := scheduledFor.UTC()
	existingNotification, fetchErr := model.MustGetNotificationByID(ctx, serviceInstance.database, runtimeCfg.Tenant.ID, notificationID)
	if fetchErr != nil {
		serviceInstance.logger.Error("Failed to fetch notification for reschedule", "notification_id", notificationID, "error", fetchErr)
		return model.NotificationResponse{}, fetchErr
	}
	if existingNotification.Status != model.StatusQueued {
		serviceInstance.logger.Warn("Rejecting reschedule because notification is not queued", "notification_id", notificationID, "status", existingNotification.Status)
		return model.NotificationResponse{}, ErrNotificationNotEditable
	}
	scheduleCopy := normalizedSchedule
	existingNotification.ScheduledFor = &scheduleCopy
	existingNotification.UpdatedAt = time.Now().UTC()
	if saveErr := model.SaveNotification(ctx, serviceInstance.database, existingNotification); saveErr != nil {
		serviceInstance.logger.Error("Failed to reschedule notification", "notification_id", notificationID, "error", saveErr)
		return model.NotificationResponse{}, saveErr
	}
	return model.NewNotificationResponse(*existingNotification), nil
}

func (serviceInstance *notificationServiceImpl) CancelNotification(ctx context.Context, notificationID string) (model.NotificationResponse, error) {
	runtimeCfg, err := serviceInstance.requireTenant(ctx)
	if err != nil {
		return model.NotificationResponse{}, err
	}
	existingNotification, fetchErr := model.MustGetNotificationByID(ctx, serviceInstance.database, runtimeCfg.Tenant.ID, notificationID)
	if fetchErr != nil {
		serviceInstance.logger.Error("Failed to fetch notification for cancellation", "notification_id", notificationID, "error", fetchErr)
		return model.NotificationResponse{}, fetchErr
	}
	if existingNotification.Status != model.StatusQueued {
		serviceInstance.logger.Warn("Rejecting cancellation because notification is not queued", "notification_id", notificationID, "status", existingNotification.Status)
		return model.NotificationResponse{}, ErrNotificationNotEditable
	}
	existingNotification.Status = model.StatusCancelled
	existingNotification.ScheduledFor = nil
	existingNotification.UpdatedAt = time.Now().UTC()
	if saveErr := model.SaveNotification(ctx, serviceInstance.database, existingNotification); saveErr != nil {
		serviceInstance.logger.Error("Failed to cancel notification", "notification_id", notificationID, "error", saveErr)
		return model.NotificationResponse{}, saveErr
	}
	return model.NewNotificationResponse(*existingNotification), nil
}

func (serviceInstance *notificationServiceImpl) StartRetryWorker(ctx context.Context) {
	worker, workerErr := scheduler.NewWorker(scheduler.Config{
		Repository:    newNotificationRetryStore(serviceInstance.database),
		Dispatcher:    newNotificationDispatcher(serviceInstance),
		Logger:        serviceInstance.logger,
		Interval:      time.Duration(serviceInstance.retryIntervalSec) * time.Second,
		MaxRetries:    serviceInstance.maxRetries,
		SuccessStatus: string(model.StatusSent),
		FailureStatus: string(model.StatusErrored),
	})
	if workerErr != nil {
		serviceInstance.logger.Error("Failed to initialize retry worker", "error", workerErr)
		return
	}
	worker.Run(ctx)
}

func (serviceInstance *notificationServiceImpl) requireTenant(ctx context.Context) (tenant.RuntimeConfig, error) {
	runtimeCfg, ok := tenant.RuntimeFromContext(ctx)
	if !ok {
		return tenant.RuntimeConfig{}, ErrMissingTenantContext
	}
	return runtimeCfg, nil
}

func (serviceInstance *notificationServiceImpl) emailSenderForTenant(runtimeCfg tenant.RuntimeConfig) (EmailSender, error) {
	if serviceInstance.defaultEmailSender != nil {
		return serviceInstance.defaultEmailSender, nil
	}
	if runtimeCfg.Email.Host == "" || runtimeCfg.Email.Username == "" || runtimeCfg.Email.Password == "" || runtimeCfg.Email.FromAddress == "" {
		return nil, fmt.Errorf("email credentials unavailable for tenant %s", runtimeCfg.Tenant.ID)
	}
	return NewSMTPEmailSender(SMTPConfig{
		Host:        runtimeCfg.Email.Host,
		Port:        strconv.Itoa(runtimeCfg.Email.Port),
		Username:    runtimeCfg.Email.Username,
		Password:    runtimeCfg.Email.Password,
		FromAddress: runtimeCfg.Email.FromAddress,
		Timeouts:    serviceInstance.config,
	}, serviceInstance.logger), nil
}

func (serviceInstance *notificationServiceImpl) smsSenderForTenant(runtimeCfg tenant.RuntimeConfig) (SmsSender, error) {
	if serviceInstance.defaultSmsSender != nil {
		return serviceInstance.defaultSmsSender, nil
	}
	if runtimeCfg.SMS == nil || runtimeCfg.SMS.AccountSID == "" || runtimeCfg.SMS.AuthToken == "" || runtimeCfg.SMS.FromNumber == "" {
		return nil, ErrSMSDisabled
	}
	return NewTwilioSmsSender(runtimeCfg.SMS.AccountSID, runtimeCfg.SMS.AuthToken, runtimeCfg.SMS.FromNumber, serviceInstance.logger, serviceInstance.config), nil
}

func (serviceInstance *notificationServiceImpl) runtimeForTenantID(ctx context.Context, tenantID string) (tenant.RuntimeConfig, error) {
	if tenantID == "" {
		return tenant.RuntimeConfig{}, ErrMissingTenantContext
	}
	if serviceInstance.tenantRepo == nil {
		return tenant.RuntimeConfig{}, ErrMissingTenantContext
	}
	return serviceInstance.tenantRepo.ResolveByID(ctx, tenantID)
}
