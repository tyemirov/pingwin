# Getting started

## Requirements

- Docker with the Compose plugin for the local stack.
- Go 1.25.4 or later for native commands.
- A Google OAuth web client for browser sign-in.
- An external SMTP account for tenant creation and notification email.
- Twilio credentials when SMS is required.

Pingwin opens its database at `DATABASE_PATH` through the GORM driver.
SMTP submission additionally requires a verified sender domain and public TLS for an external client.
The [SMTP setup guide](smtp-setup.md) covers DNS and listener configuration.

## Prepare the local stack

Clone the repository and enter its root.

```bash
git clone https://github.com/tyemirov/pingwin.git
cd pingwin
```

### Configure the local stack

1. Create `configs/.env.pingwin` with the complete [local private inputs](configuration.md#local-private-inputs).
   Generate real keys.
   The tracked example values are documentation only.
2. In `web/config-ui.yaml`, set the **Local Docker** Google `clientId` to your OAuth web client ID.
3. Authorize `http://localhost:8080` as a JavaScript origin in that Google OAuth client.
4. Keep the local origin in Pingwin `HTTP_ALLOWED_ORIGIN1`.
   The local TAuth URL is `http://localhost:8082`.

### Local TAuth store

TAuth keeps its tenants in an encrypted database and rejects tenant YAML.
`make up` runs `scripts/local-tauth.sh` before Compose starts.
On the first run, the script downloads the `tauth-test-fixture` tool of the TAuth release in `docker-compose.yaml`.
The tool creates an owner, an App, and the local tenant in `.local/tauth/store`.
The tenant uses these values:

| Tenant value | Source |
| --- | --- |
| Tenant ID | **Local Docker** `tenantId` in `web/config-ui.yaml` |
| Google web client ID | **Local Docker** Google `clientId` in `web/config-ui.yaml` |
| Origin | `http://localhost:8080` |
| Signing key | `TAUTH_SIGNING_KEY` in `configs/.env.pingwin` |
| Session cookie name | `TAUTH_COOKIE_NAME` in `configs/.env.pingwin` |

Compose mounts the store at `/tauth-fixture`, and TAuth starts with `/tauth-fixture/service.yaml`.
Later runs reuse the store.
If one of these values changes, the script stops.
Run `make reset-tauth` to remove the store and its local TAuth accounts, and then run `make up`.
The fixture tool supports macOS ARM64 and Linux AMD64.
On another platform, set `TAUTH_TEST_FIXTURE_BIN` to the absolute path of a fixture executable.

### Start the stack

Run `make up`.

The `dev` profile builds Pingwin from the local Dockerfile.
TAuth uses the pinned published image. ghttp uses its published image.
The browser loads shared `mpr-ui` assets from their configured network URLs.

| Service | Local address |
| --- | --- |
| Browser workspace | `http://localhost:8080` |
| HTTP API | `http://localhost:8081` |
| TAuth | `http://localhost:8082` |
| gRPC (loopback only) | `127.0.0.1:50051` |
| SMTP forwarding, when enabled | Host `8025` to container `25` |
| SMTP submission, when enabled | Host `1587` to container `587`, host `8465` to container `465` |

An SMTP port mapping does not enable its listener.
The local private inputs disable both SMTP listeners until the SMTP setup procedure is completed.

Compose keeps the database in the `pinguin-data` volume declaration.
Docker can prefix the actual volume name with the Compose project name.
The image declares `/web` as a separate UI volume.
Compose mounts the `pingwin-web` volume at `/web` for Pingwin and ghttp.

## Send the first notification

1. Open [the local workspace](http://localhost:8080).
2. Sign in through the shared header.
3. Open **Tenants** and create a tenant with a display name and complete external SMTP profile.
4. Save the API key from the creation dialog.
   Pingwin displays the raw key once.
5. Build the native CLI:

   ```bash
   go build -o bin/pingwin-cli ./cmd/client
   ```

6. Read the key into the current shell without shell-history text:

   ```bash
   read -r PINGWIN_API_KEY
   ```

7. Send an immediate email to an address that you can inspect:

   ```bash
   ./bin/pingwin-cli send \
     --grpc-server-addr 127.0.0.1:50051 \
     --transport plaintext \
     --api-key "$PINGWIN_API_KEY" \
     --type email \
     --recipient you@example.com \
     --subject "Pingwin first send" \
     --message "Hello from Pingwin"
   ```

8. Open **Event log** and select the same tenant.
   Find the returned notification ID and inspect its status.
9. Confirm receipt in the destination inbox.
   Status `sent` alone establishes provider handoff.

An immediate provider failure can produce an `errored` record for later retry.
The [API guide](api.md) provides status retrieval, schedules, attachment examples, and queued actions.

## Stop and inspect the stack

Run `make down` to stop the default stack.

For a published Pingwin image, use the `docker` profile:

```bash
COMPOSE_PROFILE=docker make up
COMPOSE_PROFILE=docker make down
```

That profile uses the same local TAuth store and ghttp image.
Its Pingwin service is named `pingwin`.
Its gRPC listener also uses `127.0.0.1:50051` on the host.

Inspect Compose volumes with:

```bash
docker compose volumes
```

For a known actual volume name, inspect its details with `docker volume inspect <actual-volume-name>`.
The Compose declaration retains its existing `pinguin-data` identity.

## Native server startup

Native startup uses `configs/config.yml`, rather than the template filename.
Prepare that file from the tracked template:

```bash
cp configs/config.pingwin.yml configs/config.yml
```

Supply every referenced variable through the process environment.
For a private file with shell-compatible assignments, load it in a subshell:

```bash
(
  set -a
  . ./configs/.env.pingwin
  set +a
  ./bin/pingwin
)
```

For native use, set `DATABASE_PATH` to a host path before startup.
The Compose path `/app/data/pingwin.db` is container-specific.
Build the server first with `make build`.
For development, `go run ./cmd/server` is the direct source command.
The native server listens on `:50051`.
An empty database receives the managed schema.

Run one server for each database.
Native use with HTTP still requires the configured TAuth service and browser assets.
A separate empty database starts with zero tenants.
Tenant creation and an API key must precede its first gRPC request.

## Failure diagnosis

- For a missing-variable or schema error, correct the named input before restart.
- For HTTP authentication failure, compare signing keys, cookie names, tenant IDs, origins, and Google client IDs.
- For a refused gRPC connection, verify the active Compose profile and the Pingwin container's health.
- For email failure, inspect the tenant SMTP profile and notification status.
- For configuration errors, run the [doctor procedure](configuration.md#configuration-validation).
