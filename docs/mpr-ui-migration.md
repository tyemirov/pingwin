# Shared UI Migration

I004 completed Pingwin source preparation for the shared authentication and footer contracts under mpr-ui I009.
The four pages retain their declarative bootstrap and literal `@latest` assets.
The application owns `web/config-ui.yaml`.
Each environment declares `auth.providers.google`, `auth.providers.apple`, and `auth.providers.password`.
Google is enabled. Apple and password are disabled.
The Google client identifiers, tenant identifiers, origins, and endpoint paths retain their configured values.
The explicit session endpoint remains `/auth/session`.

The shared library controls authentication. Pingwin consumes its documented events through `sessionBridge.js`.
Protected requests use `MPRUI.authenticatedFetch` with the mounted header as their host.
The HTTP API checks authentication before all protected domain handlers.
The transport declares `mutationReplay: "authorization-before-domain-work"` to permit one retry after session recovery.
The retry preserves the request body, credential values, and idempotency key.
The shared footer uses `menu` for its seven-service catalog.

## Validation

Run `make test-shared-ui` to verify each page at mobile and desktop widths.
Run `make test-frontend` for the complete browser suite.
Run `make ci` for Go format checks, analysis, and unit coverage.
Local CI provides the application validation result. GitHub Actions runs only the unit suite.

The browser suite loads the real shared candidate at the production asset URLs.
`tests/e2e/shared-ui-candidate.json` records its immutable revision and SHA-256 digests.
The test boundary verifies each digest before it serves those bytes.
The suite uses the application pages, real shared components, and the local API test server.
Google responses remain controlled test inputs.
The tests exercise authentication, session restoration, tenant operations, notification operations, SMTP operations, layout, and themes.
The historical I004 qualification used B069 revision `768f25936497c5aabd426197d21c2100b6e5d9a1`.
Ten focused browser checks passed against the verified candidate assets.
Two recovery scenarios first reproduced B008 at phone and desktop widths.
After the correction, each recovered read succeeds and each retried create operation stores one tenant in the local API test server.
The scenarios preserve the form payload and request identity, then verify reload and logout.
For I004, `make ci` passed all 65 browser checks and 100 percent Go coverage.

## Activation

I004 source acceptance is complete. Production operations have separate records.
The November 12, 2026 [deployment record](deployment.md#recorded-operational-status) reports successful hosted Google sign-in for the Pingwin origin.
It does not record completed cache, session restoration, or sign-out checks for the shared migration.
Reconcile coordinated publication under mpr-ui I009 and record those remaining checks here.
The owner controls production activation.
Complete consumer preparation under mpr-ui I009 before shared publication.
Use `mpr-ui/docs/config-migration-deployment-plan.md` for the coordinated interruption and cache procedure.
Verify the published HTML, YAML, loader, bundle, and CSS as one current contract.
Verify real Google sign-in, session restoration, and sign-out on the hosted frontend.
Keep the managed tenant recovery records separate from this source migration. F001 retires the obsolete converter.

The [public asset record](mpr-ui/public-assets-2026-09-09.json) contains eight HTTP observations from one network location.
The application pages and configuration declare `max-age=600`.
The shared assets declare `max-age=604800` and `s-maxage=43200`.
Browser cache qualification remains a separate acceptance requirement.

## Theme Control

The footer uses the `theme-control` contract.
`mpr-ui` keeps the selected mode under `pingwin.theme`.
The browser tests use `mpr-ui` commit `d29f43b96991ff409db968f56e6b3fc57b6d20e0` (`v4.3.5`).
Production asset URLs retain `@latest`.
The four pages use the explicit light/dark switch and one `pingwin.theme` storage key.
The shared theme manager owns storage writes.
The application no longer writes the same selection after a theme event.
Central browser acceptance verified pointer selection, keyboard selection, and reload for each mode.
Repository CI verifies the real pages with the pinned `v4.3.5` assets.
