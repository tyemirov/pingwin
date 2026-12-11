package db

import "time"

// The types in this file are a frozen copy of the v1.2.0 schema.
// The baseline schema migration makes or validates these tables.
// Do not change these types. Add a schema migration for each model change.

type baselineNotification struct {
	ID                uint    `gorm:"primaryKey"`
	TenantID          string  `gorm:"index;uniqueIndex:idx_notification_tenant_idempotency_key,priority:1"`
	NotificationID    string  `gorm:"index:idx_tenant_notification,unique"`
	IdempotencyKey    *string `gorm:"uniqueIndex:idx_notification_tenant_idempotency_key,priority:2"`
	RequestDigest     string
	NotificationType  string
	Recipient         string
	Subject           string
	Message           string
	ProviderMessageID string
	Status            string
	RetryCount        int
	LastAttemptedAt   time.Time
	ScheduledFor      *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
	Attachments       []baselineNotificationAttachment `gorm:"foreignKey:NotificationID,TenantID;references:NotificationID,TenantID;constraint:OnDelete:CASCADE"`
}

func (baselineNotification) TableName() string { return "notifications" }

type baselineNotificationAttachment struct {
	ID             uint   `gorm:"primaryKey"`
	TenantID       string `gorm:"index"`
	NotificationID string `gorm:"index"`
	Filename       string
	ContentType    string
	Data           []byte `gorm:"type:blob"`
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (baselineNotificationAttachment) TableName() string { return "notification_attachments" }

type baselineTenant struct {
	ID           string `gorm:"primaryKey"`
	OwnerUserID  string `gorm:"index;not null"`
	DisplayName  string `gorm:"not null"`
	SupportEmail string
	Version      uint64 `gorm:"not null;default:1"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (baselineTenant) TableName() string { return "tenants" }

type baselineEmailProfile struct {
	ID             string `gorm:"primaryKey"`
	TenantID       string `gorm:"uniqueIndex;not null"`
	Host           string `gorm:"not null"`
	Port           int    `gorm:"not null"`
	UsernameCipher []byte `gorm:"not null"`
	PasswordCipher []byte `gorm:"not null"`
	FromAddress    string `gorm:"not null"`
	Version        uint64 `gorm:"not null;default:1"`
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (baselineEmailProfile) TableName() string { return "email_profiles" }

type baselineSMSProfile struct {
	ID               string `gorm:"primaryKey"`
	TenantID         string `gorm:"uniqueIndex;not null"`
	AccountSIDCipher []byte `gorm:"column:account_sid_cipher;not null"`
	AuthTokenCipher  []byte `gorm:"not null"`
	FromNumber       string `gorm:"not null"`
	Version          uint64 `gorm:"not null;default:1"`
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func (baselineSMSProfile) TableName() string { return "sms_profiles" }

type baselineAPICredential struct {
	ID            string `gorm:"primaryKey"`
	TenantID      string `gorm:"uniqueIndex;not null"`
	SecretDigest  []byte `gorm:"not null"`
	DisplayPrefix string `gorm:"not null"`
	LastUsedAt    *time.Time
	Version       uint64 `gorm:"not null;default:1"`
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

func (baselineAPICredential) TableName() string { return "api_credentials" }

type baselineIdempotencyRecord struct {
	ID             string `gorm:"primaryKey"`
	OwnerUserID    string `gorm:"uniqueIndex:idx_tenant_idempotency_owner_operation_key;not null"`
	Operation      string `gorm:"uniqueIndex:idx_tenant_idempotency_owner_operation_key;not null"`
	RequestKey     string `gorm:"uniqueIndex:idx_tenant_idempotency_owner_operation_key;not null"`
	RequestDigest  []byte `gorm:"not null"`
	TenantID       string `gorm:"index;not null"`
	ResponseStatus int    `gorm:"not null"`
	ResponseBody   []byte `gorm:"not null"`
	CreatedAt      time.Time
}

func (baselineIdempotencyRecord) TableName() string { return "idempotency_records" }

type baselineSenderDomain struct {
	ID                uint   `gorm:"primaryKey"`
	TenantID          string `gorm:"index;not null"`
	Domain            string `gorm:"uniqueIndex;not null"`
	Status            string `gorm:"index"`
	VerificationToken string
	LastCheckedAt     *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

func (baselineSenderDomain) TableName() string { return "sender_domains" }

type baselineIdentity struct {
	ID             string `gorm:"primaryKey"`
	TenantID       string `gorm:"index;not null"`
	EmailAddress   string `gorm:"uniqueIndex"`
	Username       string `gorm:"uniqueIndex"`
	PasswordSalt   []byte
	PasswordDigest []byte
	PasswordCipher []byte
	Status         string `gorm:"index"`
	LastUsedAt     *time.Time
	ForwardTo      []baselineForwardRecipient `gorm:"foreignKey:IdentityID;constraint:OnDelete:CASCADE"`
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (baselineIdentity) TableName() string { return "identities" }

type baselineForwardRecipient struct {
	ID           string `gorm:"primaryKey"`
	IdentityID   string `gorm:"index:idx_smtp_forward_identity_email,unique"`
	EmailAddress string `gorm:"index:idx_smtp_forward_identity_email,unique"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (baselineForwardRecipient) TableName() string { return "forward_recipients" }

func baselineModels() []interface{} {
	return []interface{}{
		&baselineNotification{},
		&baselineNotificationAttachment{},
		&baselineTenant{},
		&baselineEmailProfile{},
		&baselineSMSProfile{},
		&baselineAPICredential{},
		&baselineIdempotencyRecord{},
		&baselineSenderDomain{},
		&baselineIdentity{},
		&baselineForwardRecipient{},
	}
}
