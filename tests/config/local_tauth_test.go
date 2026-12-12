package tests

import (
	"regexp"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	localTAuthScriptPath        = "scripts/local-tauth.sh"
	localTAuthImageRepository   = "ghcr.io/tyemirov/tauth:"
	localTAuthStoreMount        = "./.local/tauth/store:/tauth-fixture"
	localTAuthServiceConfigPath = "/tauth-fixture/service.yaml"
	localBrowserEnvironment     = "Local Docker"
	localBrowserOrigin          = "http://localhost:8080"
	localTAuthURL               = "http://localhost:8082"
)

// TestLocalTAuthServesPreparedStore keeps the local TAuth service on the store that scripts/local-tauth.sh prepares.
func TestLocalTAuthServesPreparedStore(t *testing.T) {
	var document composeDocument
	if unmarshalErr := yaml.Unmarshal(readRepoFile(t, "docker-compose.yaml"), &document); unmarshalErr != nil {
		t.Fatalf("parse docker-compose.yaml: %v", unmarshalErr)
	}
	tauth := requireComposeService(t, document, "tauth")

	scriptRelease := regexp.MustCompile(`(?m)^readonly tauth_release="([0-9]+\.[0-9]+\.[0-9]+)"$`).FindSubmatch(readRepoFile(t, localTAuthScriptPath))
	if scriptRelease == nil {
		t.Fatalf("%s must declare tauth_release", localTAuthScriptPath)
	}
	if expectedImage := localTAuthImageRepository + string(scriptRelease[1]); tauth.Image != expectedImage {
		t.Fatalf("tauth image must be the fixture release %q, got %q", expectedImage, tauth.Image)
	}
	if !slices.Equal(tauth.Command, []string{"--config", localTAuthServiceConfigPath}) {
		t.Fatalf("tauth must start with the prepared service config, got %v", tauth.Command)
	}
	if !slices.Equal(tauth.Volumes, []string{localTAuthStoreMount}) {
		t.Fatalf("tauth must mount only the prepared store, got %v", tauth.Volumes)
	}
	if len(tauth.EnvFile) != 0 {
		t.Fatalf("tauth takes no env file because the prepared store holds its tenant, got %v", tauth.EnvFile)
	}
}

// TestLocalBrowserProfileSelectsPreparedTenant keeps the browser profile that scripts/local-tauth.sh reads.
func TestLocalBrowserProfileSelectsPreparedTenant(t *testing.T) {
	var document mprUIConfigDocument
	if unmarshalErr := yaml.Unmarshal(readRepoFile(t, "web", "config-ui.yaml"), &document); unmarshalErr != nil {
		t.Fatalf("parse web/config-ui.yaml: %v", unmarshalErr)
	}

	var localEnvironments []mprUIEnvironment
	for _, environment := range document.Environments {
		if environment.Description == localBrowserEnvironment {
			localEnvironments = append(localEnvironments, environment)
		}
	}
	if len(localEnvironments) != 1 {
		t.Fatalf("web/config-ui.yaml must declare exactly one %q environment, got %d", localBrowserEnvironment, len(localEnvironments))
	}
	local := localEnvironments[0]
	if !slices.Equal(local.Origins, []string{localBrowserOrigin}) {
		t.Fatalf("%q must use origin %q, got %v", localBrowserEnvironment, localBrowserOrigin, local.Origins)
	}
	if local.Auth["tauthUrl"] != localTAuthURL {
		t.Fatalf("%q must use TAuth %q, got %#v", localBrowserEnvironment, localTAuthURL, local.Auth["tauthUrl"])
	}
	if tenantID, isString := local.Auth["tenantId"].(string); !isString || tenantID == "" {
		t.Fatalf("%q must set tenantId, got %#v", localBrowserEnvironment, local.Auth["tenantId"])
	}
	providers, _ := local.Auth["providers"].(map[string]any)
	google, _ := providers["google"].(map[string]any)
	if clientID, isString := google["clientId"].(string); !isString || clientID == "" {
		t.Fatalf("%q must set the Google clientId, got %#v", localBrowserEnvironment, google["clientId"])
	}
}
