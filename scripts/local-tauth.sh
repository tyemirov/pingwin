#!/usr/bin/env bash
# Prepares the local TAuth store for the Compose stack.
#
# TAuth keeps tenants in its encrypted database and rejects tenant YAML.
# This script runs the published tauth-test-fixture tool one time. The tool creates
# an owner, an App, and the local Pingwin tenant through TAuth-owned operations.
# The ordinary TAuth service then serves that store and validates real Google sign-in.
set -euo pipefail

# The fixture release must equal the TAuth image tag in docker-compose.yaml.
readonly tauth_release="2.2.39"
readonly tauth_repository_url="https://github.com/tyemirov/TAuth"

readonly repository_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
readonly state_root="${repository_root}/.local/tauth"
readonly store_directory="${state_root}/store"
readonly input_file="${state_root}/fixture-input.json"
readonly pingwin_env_file="${repository_root}/configs/.env.pingwin"
readonly browser_config_file="${repository_root}/web/config-ui.yaml"
readonly browser_environment="Local Docker"

readonly app_id="pingwin-local"
readonly tenant_display_name="Pingwin Local"
readonly tenant_origin="http://localhost:8080"
readonly listen_addr=":8082"
readonly refresh_cookie_name="pingwin_refresh"
readonly session_ttl="30m"
readonly refresh_ttl="720h"
readonly nonce_ttl="5m"

fail() {
  printf 'local TAuth: %s\n' "$1" >&2
  exit 1
}

# Reads one key from the private Pingwin env file.
pingwin_env_value() {
  local key="$1"
  local line
  line="$(grep -E "^${key}=" "${pingwin_env_file}" | tail -n 1 || true)"
  [[ -n "${line#*=}" ]] || fail "${pingwin_env_file} must define ${key}"
  printf '%s' "${line#*=}"
}

# Reads one auth value from the local browser profile in web/config-ui.yaml.
browser_auth_value() {
  local key="$1"
  local value
  value="$(awk -v environment="${browser_environment}" -v key="${key}" '
    $0 ~ "- description: " environment "$" { selected = 1; next }
    selected && /- description: / { exit }
    selected && $1 == key ":" { print $2; exit }
  ' "${browser_config_file}")"
  [[ -n "${value}" ]] || fail "${browser_config_file} must set ${key} for ${browser_environment}"
  printf '%s' "${value}"
}

require_plain_value() {
  local name="$1"
  local value="$2"
  [[ "${value}" =~ ^[A-Za-z0-9._-]+$ ]] || fail "${name} must contain only letters, digits, dots, underscores, or hyphens"
}

# Signing keys can be hex or base64 text. The script writes them into JSON without escaping.
require_key_value() {
  local name="$1"
  local value="$2"
  [[ "${value}" =~ ^[A-Za-z0-9+/=._-]+$ ]] || fail "${name} must contain only letters, digits, or the characters + / = . _ -"
}

fixture_platform() {
  case "$(uname -s)-$(uname -m)" in
    Darwin-arm64) printf 'darwin-arm64' ;;
    Linux-x86_64) printf 'linux-amd64' ;;
    *) fail "TAuth ${tauth_release} publishes no fixture for $(uname -s)-$(uname -m). Set TAUTH_TEST_FIXTURE_BIN to an absolute fixture executable path" ;;
  esac
}

# Installs the fixture executable of the selected TAuth release, or uses TAUTH_TEST_FIXTURE_BIN.
fixture_executable() {
  if [[ -n "${TAUTH_TEST_FIXTURE_BIN:-}" ]]; then
    [[ "${TAUTH_TEST_FIXTURE_BIN}" == /* && -f "${TAUTH_TEST_FIXTURE_BIN}" ]] || fail "TAUTH_TEST_FIXTURE_BIN must be an absolute file path"
    printf '%s' "${TAUTH_TEST_FIXTURE_BIN}"
    return
  fi
  local executable="${state_root}/bin/tauth-test-fixture-${tauth_release}"
  if [[ ! -f "${executable}" ]]; then
    local platform archive download_directory
    platform="$(fixture_platform)"
    download_directory="$(mktemp -d "${state_root}/download.XXXXXX")"
    archive="${download_directory}/tauth-test-fixture.tar.gz"
    curl -fsSL -o "${archive}" "${tauth_repository_url}/releases/download/v${tauth_release}/tauth-test-fixture-${platform}.tar.gz" \
      || fail "download the TAuth ${tauth_release} fixture for ${platform}"
    [[ "$(tar -tzf "${archive}")" == "tauth-test-fixture" ]] || fail "the TAuth ${tauth_release} fixture archive must contain only tauth-test-fixture"
    tar -xzf "${archive}" -C "${download_directory}"
    mkdir -p "${state_root}/bin"
    mv "${download_directory}/tauth-test-fixture" "${executable}"
    rm -rf "${download_directory}"
  fi
  printf '%s' "${executable}"
}

main() {
  [[ -f "${pingwin_env_file}" ]] || fail "create ${pingwin_env_file} from docs/configuration.md"

  local tenant_id google_client_id signing_key session_cookie_name input
  tenant_id="$(browser_auth_value tenantId)"
  google_client_id="$(browser_auth_value clientId)"
  signing_key="$(pingwin_env_value TAUTH_SIGNING_KEY)"
  session_cookie_name="$(pingwin_env_value TAUTH_COOKIE_NAME)"
  require_plain_value "tenantId" "${tenant_id}"
  require_plain_value "clientId" "${google_client_id}"
  require_key_value "TAUTH_SIGNING_KEY" "${signing_key}"
  require_plain_value "TAUTH_COOKIE_NAME" "${session_cookie_name}"

  input="$(printf '{"schema":"tauth.test-fixture.v1","test_only":true,"app_id":"%s","server":{"listen_addr":"%s"},"tenant":{"id":"%s","display_name":"%s","origin":"%s","google_web_client_id":"%s","google_native_client_id":"%s","jwt_signing_key":"%s","session_cookie_name":"%s","refresh_cookie_name":"%s","session_ttl":"%s","refresh_ttl":"%s","nonce_ttl":"%s"}}' \
    "${app_id}" "${listen_addr}" "${tenant_id}" "${tenant_display_name}" "${tenant_origin}" \
    "${google_client_id}" "${google_client_id}" "${signing_key}" "${session_cookie_name}" \
    "${refresh_cookie_name}" "${session_ttl}" "${refresh_ttl}" "${nonce_ttl}")"

  mkdir -p "${state_root}"
  if [[ -d "${store_directory}" ]]; then
    [[ -f "${input_file}" && "$(cat "${input_file}")" == "${input}" ]] \
      || fail "the local TAuth inputs changed. Run 'make reset-tauth', then 'make up', to prepare a new store"
    return
  fi

  local executable
  executable="$(fixture_executable)"
  printf '%s' "${input}" > "${input_file}"
  CI=1 "${executable}" --input "${input_file}" --output-dir "${store_directory}" </dev/null
  printf 'local TAuth: prepared tenant %s for %s in %s\n' "${tenant_id}" "${tenant_origin}" "${store_directory}"
}

main "$@"
