//go:build integration

package smtpsubmission

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tyemirov/pingwin/internal/db/dbtest"
	"github.com/tyemirov/pingwin/internal/smtpidentity"
	"gorm.io/gorm"
)

var errStorageUnavailable = errors.New("storage temporarily unavailable")

func TestIntegrationSMTPSubmissionRetriesAuthenticationAfterStorageRecovers(t *testing.T) {
	database, repository, identity, password := newSMTPAuthIdentity(t)
	var storageUnavailable atomic.Bool
	err := database.Callback().Query().Before("gorm:query").Register("pingwin:auth_storage_unavailable", func(tx *gorm.DB) {
		if storageUnavailable.Load() {
			tx.AddError(errStorageUnavailable)
		}
	})
	if err != nil {
		t.Fatalf("register storage failure: %v", err)
	}
	fixture := newSMTPIntegrationFixture(t, func(config *Config) {
		config.Authenticator = repository
		config.AuthFailureLimit = 2
	})
	client := fixture.dial(t)
	defer client.close()
	client.expectCode(t, "220")
	client.send(t, "AUTH PLAIN "+plainAuthPayload(identity.Username, "wrong-password"))
	client.expectCode(t, "535")

	storageUnavailable.Store(true)
	for attempt := 0; attempt < 3; attempt++ {
		client.send(t, "AUTH PLAIN "+plainAuthPayload(identity.Username, password))
		client.expectCode(t, "454 4.7.0 ")
	}
	client.send(t, "MAIL FROM:<alice@example.com>")
	client.expectCode(t, "530")

	storageUnavailable.Store(false)
	client.send(t, "AUTH PLAIN "+plainAuthPayload(identity.Username, password))
	client.expectCode(t, "235")
}

func TestIntegrationSMTPSubmissionAuthenticatesWhenUsageWriteFails(t *testing.T) {
	database, repository, identity, password := newSMTPAuthIdentity(t)
	var usageWriteFails atomic.Bool
	usageWriteFails.Store(true)
	failWrite := func(tx *gorm.DB) {
		if usageWriteFails.Load() {
			tx.AddError(errStorageUnavailable)
		}
	}
	callbacks := database.Callback()
	for _, registerErr := range []error{
		callbacks.Create().Before("gorm:create").Register("pingwin:usage_write_failure", failWrite),
		callbacks.Update().Before("gorm:update").Register("pingwin:usage_write_failure", failWrite),
		callbacks.Delete().Before("gorm:delete").Register("pingwin:usage_write_failure", failWrite),
	} {
		if registerErr != nil {
			t.Fatalf("register write failure: %v", registerErr)
		}
	}
	type usageResult struct {
		usedAt time.Time
		err    error
	}
	usage := make(chan usageResult, 2)
	fixture := newSMTPIntegrationFixture(t, func(config *Config) {
		config.Authenticator = repository
		config.IdentityUsageRecorder = identityUsageRecorderFunc(func(ctx context.Context, authenticated smtpidentity.AuthenticatedIdentity, usedAt time.Time) error {
			err := repository.RecordIdentityUse(ctx, authenticated, usedAt)
			usage <- usageResult{usedAt: usedAt, err: err}
			return err
		})
	})
	client := fixture.dial(t)
	defer client.close()
	client.expectCode(t, "220")

	client.send(t, "AUTH PLAIN "+plainAuthPayload(identity.Username, password))
	client.expectCode(t, "235")
	client.send(t, "MAIL FROM:<alice@example.com>")
	client.expectCode(t, "250")
	failedUsage := receiveWithin(t, usage)
	if !errors.Is(failedUsage.err, errStorageUnavailable) {
		t.Fatalf("expected usage write failure, got %v", failedUsage.err)
	}

	usageWriteFails.Store(false)
	nextClient := fixture.dial(t)
	defer nextClient.close()
	nextClient.expectCode(t, "220")
	nextClient.send(t, "AUTH PLAIN "+plainAuthPayload(identity.Username, password))
	nextClient.expectCode(t, "235")

	recordedUsage := receiveWithin(t, usage)
	if recordedUsage.err != nil {
		t.Fatalf("record use after storage recovery: %v", recordedUsage.err)
	}
	var stored smtpidentity.Identity
	if err := database.Where(&smtpidentity.Identity{ID: identity.ID}).First(&stored).Error; err != nil {
		t.Fatalf("read recorded usage: %v", err)
	}
	if stored.LastUsedAt == nil || !stored.LastUsedAt.Equal(recordedUsage.usedAt) {
		t.Fatalf("expected usage timestamp %v, got %v", recordedUsage.usedAt, stored.LastUsedAt)
	}
}

func TestIntegrationSMTPSubmissionReturns454WhenAuthorizationReadFails(t *testing.T) {
	testCases := []struct {
		name  string
		match func(*gorm.Statement) bool
	}{
		{name: "sender domain", match: func(statement *gorm.Statement) bool {
			_, isDomain := statement.Dest.(*smtpidentity.SenderDomain)
			return isDomain
		}},
		{name: "active credential", match: func(statement *gorm.Statement) bool {
			_, isIdentity := statement.Dest.(*smtpidentity.Identity)
			return isIdentity && len(statement.Selects) > 0
		}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			database, repository, identity, password := newSMTPAuthIdentity(t)
			err := database.Callback().Query().Before("gorm:query").Register("pingwin:auth_read_error", func(tx *gorm.DB) {
				if testCase.match(tx.Statement) {
					tx.AddError(errStorageUnavailable)
				}
			})
			if err != nil {
				t.Fatalf("register auth read failure: %v", err)
			}
			fixture := newSMTPIntegrationFixture(t, func(config *Config) {
				config.Authenticator = repository
			})
			client := fixture.dial(t)
			defer client.close()
			client.expectCode(t, "220")
			client.send(t, "AUTH PLAIN "+plainAuthPayload(identity.Username, password))
			client.expectCode(t, "454 4.7.0 Temporary authentication failure")
			client.send(t, "MAIL FROM:<alice@example.com>")
			client.expectCode(t, "530")
		})
	}
}

func TestIntegrationSMTPSubmissionStartsImplicitTLSListener(t *testing.T) {
	server := newBareSMTPSubmissionServer(t)
	server.config.TLSListenAddr = "127.0.0.1:0"
	server.config.TLSConfig = testTLSConfig(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := server.Start(ctx); err != nil {
		t.Fatalf("start implicit TLS listener: %v", err)
	}
}

func newSMTPIntegrationFixture(t *testing.T, mutate func(*Config)) *smtpServerFixture {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	dialer := &net.Dialer{}
	return serveSMTPTestFixture(t, true, nil, mutate, listener, func(ctx context.Context) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp", listener.Addr().String())
	})
}

func newSMTPAuthIdentity(t *testing.T) (*gorm.DB, *smtpidentity.Repository, smtpidentity.PublicIdentity, string) {
	t.Helper()

	database := dbtest.Open(t)
	if err := database.AutoMigrate(&smtpidentity.SenderDomain{}, &smtpidentity.Identity{}, &smtpidentity.ForwardRecipient{}); err != nil {
		t.Fatalf("migrate SMTP identity models: %v", err)
	}
	scope := smtpidentity.AccessScope{TenantID: "test-tenant"}
	if err := database.Create(&smtpidentity.SenderDomain{
		TenantID: scope.TenantID,
		Domain:   "example.com",
		Status:   smtpidentity.SenderDomainStatusVerified,
	}).Error; err != nil {
		t.Fatalf("create verified sender domain: %v", err)
	}
	repository, err := smtpidentity.NewRepository(database, strings.Repeat("a", 64))
	if err != nil {
		t.Fatalf("create identity repository: %v", err)
	}
	identity, password, err := repository.CreateForScope(
		context.Background(),
		scope,
		mustSMTPSubmissionAddress(t, "alice@example.com"),
		[]smtpidentity.Address{mustSMTPSubmissionAddress(t, "owner@example.com")},
	)
	if err != nil {
		t.Fatalf("create SMTP identity: %v", err)
	}
	return database, repository, identity, password
}
