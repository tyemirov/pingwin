package client

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"syscall"
	"time"

	"github.com/tyemirov/pingwin/pkg/grpcapi"
	"github.com/tyemirov/pingwin/pkg/grpcutil"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// Transport selects the single protocol for a connection.
type Transport string

const (
	// TransportTLS verifies the server name and certificate against system roots.
	TransportTLS Transport = "tls"
	// TransportPlaintext permits cleartext gRPC on loopback and private IPs.
	TransportPlaintext Transport = "plaintext"
)

// ErrInvalidSettings indicates invalid connection or authentication settings.
var ErrInvalidSettings = errors.New("invalid_client_settings")

// Settings captures the reusable connection/authentication parameters for
// NotificationClient instances. Use NewSettings to construct a validated copy.
type Settings struct {
	serverAddress     string
	apiKey            string
	transport         Transport
	credentials       credentials.TransportCredentials
	connectionTimeout time.Duration
	operationTimeout  time.Duration
}

// NewSettings validates and normalizes connection/authentication parameters
// used by NotificationClient.
func NewSettings(serverAddress, apiKey string, transport Transport, connectionTimeoutSeconds, operationTimeoutSeconds int) (Settings, error) {
	address := strings.TrimSpace(serverAddress)
	if address == "" {
		return Settings{}, fmt.Errorf("%w: empty server address", ErrInvalidSettings)
	}
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return Settings{}, fmt.Errorf("%w: empty api key", ErrInvalidSettings)
	}
	if connectionTimeoutSeconds <= 0 {
		return Settings{}, fmt.Errorf("%w: invalid connection timeout %d", ErrInvalidSettings, connectionTimeoutSeconds)
	}
	if operationTimeoutSeconds <= 0 {
		return Settings{}, fmt.Errorf("%w: invalid operation timeout %d", ErrInvalidSettings, operationTimeoutSeconds)
	}
	var channelCredentials credentials.TransportCredentials
	switch transport {
	case TransportTLS:
		channelCredentials = credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12})
	case TransportPlaintext:
		channelCredentials = insecure.NewCredentials()
	default:
		return Settings{}, fmt.Errorf("%w: transport must be tls or plaintext", ErrInvalidSettings)
	}
	return Settings{
		serverAddress:     address,
		transport:         transport,
		credentials:       channelCredentials,
		apiKey:            key,
		connectionTimeout: time.Duration(connectionTimeoutSeconds) * time.Second,
		operationTimeout:  time.Duration(operationTimeoutSeconds) * time.Second,
	}, nil
}

// ServerAddress returns the normalized gRPC endpoint for this client.
func (s Settings) ServerAddress() string {
	return s.serverAddress
}

// Transport returns the caller's explicit transport selection.
func (settings Settings) Transport() Transport {
	return settings.transport
}

// APIKey returns the tenant API key attached to outgoing RPCs.
func (s Settings) APIKey() string {
	return s.apiKey
}

// ConnectionTimeout exposes the maximum time allowed to establish the gRPC
// connection.
func (s Settings) ConnectionTimeout() time.Duration {
	return s.connectionTimeout
}

// OperationTimeout exposes the per-RPC timeout used when a context is not
// provided by the caller.
func (s Settings) OperationTimeout() time.Duration {
	return s.operationTimeout
}

// NotificationClient is a thin wrapper around the generated gRPC client that
// automatically wires authentication metadata, call sizing, and optional
// polling helpers.
type NotificationClient struct {
	conn       *grpc.ClientConn
	grpcClient grpcapi.NotificationServiceClient
	apiKey     string
	logger     *slog.Logger
	settings   Settings
}

var newGRPCClient = grpc.NewClient

// Check every resolved peer before connecting, including on DNS changes.
func requirePrivatePeer(_, address string, _ syscall.RawConn) error {
	endpoint, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("resolve plaintext Pingwin peer: %w", err)
	}
	peer := endpoint.Addr().Unmap()
	if !peer.IsPrivate() && !peer.IsLoopback() {
		return fmt.Errorf("plaintext Pingwin requires a private or loopback peer, got %s", peer)
	}
	return nil
}

// NewNotificationClient constructs a client that connects on the first RPC.
func NewNotificationClient(logger *slog.Logger, settings Settings) (*NotificationClient, error) {
	dialer := &net.Dialer{Timeout: settings.ConnectionTimeout()}
	if settings.Transport() == TransportPlaintext {
		dialer.Control = requirePrivatePeer
	}
	return newNotificationClient(logger, settings, dialer.DialContext)
}

func newNotificationClient(logger *slog.Logger, settings Settings, dialContext func(context.Context, string, string) (net.Conn, error)) (*NotificationClient, error) {
	conn, err := newGRPCClient(
		settings.ServerAddress(),
		grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) {
			return dialContext(ctx, "tcp", addr)
		}),
		grpc.WithTransportCredentials(settings.credentials),
		grpc.WithDefaultCallOptions(
			grpc.MaxCallRecvMsgSize(grpcutil.MaxMessageSizeBytes),
			grpc.MaxCallSendMsgSize(grpcutil.MaxMessageSizeBytes),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to dial gRPC server: %w", err)
	}

	grpcClient := grpcapi.NewNotificationServiceClient(conn)
	return &NotificationClient{
		conn:       conn,
		grpcClient: grpcClient,
		apiKey:     settings.APIKey(),
		logger:     logger,
		settings:   settings,
	}, nil
}

// Close releases the underlying gRPC connection.
func (clientInstance *NotificationClient) Close() error {
	return clientInstance.conn.Close()
}

// SendNotification invokes the SendNotification RPC with the provided context.
func (clientInstance *NotificationClient) SendNotification(ctx context.Context, req *grpcapi.NotificationRequest) (*grpcapi.NotificationResponse, error) {
	ctx = clientInstance.withMetadata(ctx)
	resp, err := clientInstance.grpcClient.SendNotification(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// GetNotificationStatus fetches the latest server status for the supplied
// notification identifier, applying the client's default timeout.
func (clientInstance *NotificationClient) GetNotificationStatus(notificationID string) (*grpcapi.NotificationResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), clientInstance.settings.OperationTimeout())
	defer cancel()
	ctx = clientInstance.withMetadata(ctx)
	req := &grpcapi.GetNotificationStatusRequest{NotificationId: notificationID}
	resp, err := clientInstance.grpcClient.GetNotificationStatus(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

var sendPollInterval = 2 * time.Second

// SendNotificationAndWait issues a SendNotification RPC and polls for its
// terminal status until it is either sent, fails, or the client's timeout
// elapses.
func (clientInstance *NotificationClient) SendNotificationAndWait(req *grpcapi.NotificationRequest) (*grpcapi.NotificationResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), clientInstance.settings.OperationTimeout())
	defer cancel()

	resp, err := clientInstance.SendNotification(ctx, req)
	if err != nil {
		clientInstance.logger.Error("SendNotification failed", "error", err)
		return nil, err
	}
	pollTimeout := clientInstance.settings.OperationTimeout()
	startTime := time.Now()

	for {
		switch resp.Status {
		case grpcapi.Status_SENT:
			return resp, nil
		case grpcapi.Status_ERRORED:
			return resp, fmt.Errorf("notification errored")
		}

		if time.Since(startTime) > pollTimeout {
			return resp, fmt.Errorf("timeout waiting for notification to be sent")
		}

		time.Sleep(sendPollInterval)
		statusResp, statusErr := clientInstance.GetNotificationStatus(resp.NotificationId)
		if statusErr != nil {
			clientInstance.logger.Error("GetNotificationStatus failed", "notificationID", resp.NotificationId, "error", statusErr)
			return nil, statusErr
		}
		resp = statusResp
	}
}

func (clientInstance *NotificationClient) withMetadata(ctx context.Context) context.Context {
	return metadata.AppendToOutgoingContext(
		ctx,
		"authorization", "Bearer "+clientInstance.apiKey,
	)
}
