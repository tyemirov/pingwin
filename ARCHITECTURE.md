# Architecture

## System Overview

- Pingwin runs a gRPC notification service and an optional Gin HTTP API in one Go process.
- The gRPC service uses port `50051`. The local HTTP API uses port `8081`.
- Caddy terminates TLS for `pingwin-api.mprlab.com:443`. It forwards `/pingwin.NotificationService/` requests over h2c to `pingwin-grpc:50051` and other paths to `pingwin-api:8080`. The separate private LAN endpoint uses port `50052`.
- Static browser assets run separately. Production declares GitHub Pages at `https://pingwin.mprlab.com`. Local development uses the ghttp container on port `8080` and the Pingwin HTTP API on port `8081`.
- The database stores tenants, delivery profiles, API credential digests, notifications, attachments, SMTP sender domains, SMTP identities, and forwarding routes.
- A new database can start with zero tenants.
- Pingwin accesses the database only through GORM. Only the GORM driver in `internal/db/driver` depends on the database engine.
- Server startup applies pending [schema migrations](docs/development.md#schema-migrations) in one transaction and records them in the `schema_migrations` table. It then rejects any database that does not have the exact current schema.
- Tenant configuration changes take effect from the database without a service restart.

## Ownership and Authentication

- TAuth owns browser authentication. The `<mpr-header>` component starts sign-in, TAuth issues the HttpOnly session cookie, and Pingwin validates that cookie for each `/api` request.
- Pingwin uses the validated TAuth user ID as `owner_user_id`. Each browser tenant query contains both the owner user ID and tenant ID.
- A user can own more than one tenant. A foreign tenant ID returns `404` and does not disclose that tenant.
- Each tenant has exactly one API credential. The API key format is `pgn_1_<credential-uuid>_<secret>`.
- Pingwin stores only the SHA-256 digest of the 32-byte API secret. The browser shows the raw key once during tenant creation or rotation and clears it when the dialog closes.
- The gRPC interceptor validates one bearer API key and resolves its tenant.
- The interceptor adds the tenant runtime data to the request context. gRPC messages and metadata contain no caller-selected tenant ID.

## Managed Tenant Data

- A tenant contains a server-generated UUID, immutable owner user ID, display name, optional support email, version, and timestamps.
- Tenant creation stores one tenant, one email profile, and one API credential in one transaction.
- The same transaction stores an optional complete SMS profile.
- Provider usernames, passwords, Twilio account identifiers, and Twilio tokens are encrypted with `MASTER_ENCRYPTION_KEY`.
- Management responses contain safe metadata and do not contain provider secrets or raw API secrets.
- Tenant metadata, delivery profiles, and the API credential use version preconditions through `ETag` and `If-Match`.
- Tenant deletion is permanent. It removes notifications, attachments, profiles, the API credential, SMTP resources, forwarding routes, and idempotency records in one transaction.

## HTTP API

- `GET /runtime-config` returns `apiBaseUrl`, `tenantUrl`, `eventLogUrl`, `smtpRelayUrl`, and `emailDeliveryUrl`. It contains no tenant or authentication-provider data.
- `GET /healthz` is the unauthenticated readiness route.
- `/api/tenants` lists and creates owner-scoped tenants.
- `/api/tenants/:tenant_id` reads, replaces tenant metadata, and permanently deletes one tenant.
- Nested `email-profile`, `sms-profile`, and `api-credential` routes manage delivery data and the single programmatic credential.
- Nested `notifications` routes list, reschedule, and cancel tenant notifications.
- Nested `smtp-domains` and `smtp-identities` routes manage tenant-owned SMTP resources.
- Nested `email-deliveries` reads sanitized SES delivery history for the tenant's currently verified sender domains.
- Tenant creation requires `Idempotency-Key`. Mutating an existing versioned resource requires `If-Match`.
- Authenticated responses use `Cache-Control: private, no-store`.
- CORS permits configured browser origins and credentials. Forwarding headers affect `source_ip` only when the direct peer is in `web.trustedProxies`.

## Notification Runtime

- The gRPC API credential defines the tenant for each programmatic notification request.
- The retry worker resolves fresh tenant provider data before each retry.
- Email uses the tenant external SMTP profile. SMS uses the optional tenant Twilio profile.
- Scheduled and errored notifications remain in the database for retry processing.

## SMTP Submission and Forwarding

- SMTP sender domains, identities, identity credentials, and forwarding routes belong to one tenant.
- Sender-domain names and identity email addresses are globally unique.
- The SMTP relay page requires a tenant selection before it loads or changes SMTP resources.
- `smtpSubmission` and `smtpForwarding` remain service configuration because their listeners and upstream relays are shared infrastructure.
- The optional submission listener authenticates an exact SMTP identity. It relays through `smtpSubmission.relay` or delivers to recipient MX hosts when `deliveryMode` is `direct`.
- The optional forwarding listener accepts mail only for active identities that have forwarding recipients. It stores no mailbox or message body.
- The versionless manifest declares SMTPS on `pingwin-api.mprlab.com:465` and MX delivery on `mx.pingwin.mprlab.com:25` through gateway-owned listeners.

## Browser Structure

- `index.html` is the public landing page. `tenants.html`, `event-log.html`, `smtp-relay.html`, and `email-delivery.html` are authenticated workspaces.
- `web/js/runtime-config.js` buffers the latest public `mpr-ui` authentication event before the application module loads.
- `web/js/core/sessionBridge.js` consumes the buffered event and the optional public profile snapshot.
- `web/js/core/apiClient.js` owns the nested tenant HTTP routes.
- `web/js/ui/tenantManagement.js` owns tenant creation, update, credential rotation, and permanent deletion.
- Event log, SMTP relay, and Email delivery require a selected owner tenant.
- Each page uses the shared MPR header, four workspace destinations, and the seven-service MPR footer.
- The shared header contains the brand, Tenants, Event log, SMTP relay, Email delivery, Docs, authentication, profile, and theme controls.
- The active destination uses `aria-current="page"`.
- The shared footer opens the seven-service **Built By Marco Polo Research Lab** catalog.
- The workspace uses compact MPR styles with dark surfaces, dense controls, status chips, and a narrow work surface.
- Event log uses responsive records and dialogs for queued actions.
- SMTP relay keeps sender domains collapsed and expands one DNS setup at a time.
- Identity creation and forwarding edits use separate forms.
- Each section uses one Alpine component with shared events and centralized strings.
- `web/js/ui/notificationsList.js` owns Event log behavior.
- `smtpDomains.js`, `smtpIdentities.js`, and `smtpCredentialsDialog.js` own SMTP workflows.
- `emailDelivery.js` owns recent delivery search, automatic updates, recipient outcomes, observed forwarding links, and removal of expired entries.
- The shared shell owns cross-tab authentication state.
- Pingwin consumes the public `mpr-ui` events and optional profile snapshot.
- Tenant API keys are displayed once during creation or rotation.
- Detailed setup and runtime procedures are in the [documentation index](README.md#documentation).

## Configuration and Deployment

- `configs/config.pingwin.yml` contains only service settings: database, logging, encryption, TAuth validation, HTTP, SMTP submission, and SMTP forwarding.
- Runtime configuration and `.mprlab/deploy/resources.yml` contain no tenant definitions, tenant provider values, or global gRPC token.
- `.mprlab/deploy/resources.yml` is the versionless production declaration.
- The obsolete conversion command and package have been removed after authorized tenant recovery.
- Server startup applies the registered schema migrations to every database. It validates the exact current schema before any listener opens.
- The [production recovery record](docs/multitenancy-plan.md#production-data-conversion) preserves owner assignments, acceptance evidence, and operational limits.

## Provider Delivery History

- The optional `emailDelivery` service configuration selects a CloudWatch Logs group and an explicit read-only AWS credential.
- `internal/delivery` uses the official AWS SDK, validates SES event envelopes, authorizes exact verified sender domains, and returns recipient-level outcomes.
- Freely editable tenant email-profile From addresses never authorize log access.
- The service excludes mail predating domain registration and enforces a moving 24-hour mail and event window.
- It aggregates each SES message ID before pagination, preserving delivery evidence across out-of-order events and later complaints.
- Forwarding correlation uses observed headers and authorized parent and child attempts; it does not authenticate original-message ownership.
- The API exposes no raw headers, message bodies, AWS credentials, or provider filter controls.
- Pingwin keeps no second delivery-history store or cache. CloudWatch's retention and asynchronous physical deletion remain provider concerns.
- Runtime activation and exact permissions are in the [delivery-history guide](docs/ses-delivery-logging.md).

## Validation

- `make test-coverage` requires 100% Go statement coverage from the unit suite.
- `make test-integration` runs the tagged Go tests through CLI, service, storage, and lifecycle boundaries.
- `make test-frontend` runs the Playwright browser suite against `tests/support/devServer.js`.
- `make ci` runs Go format checks, analysis, and the unit coverage gate.
- GitHub Actions runs `make test` for every pull request and every push to `master`.
