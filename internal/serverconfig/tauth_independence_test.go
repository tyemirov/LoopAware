package serverconfig_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarkoPoloResearchLab/loopaware/internal/serverconfig"
	"github.com/stretchr/testify/require"
)

func TestTAuthVerificationNeedsNoServiceAddress(testingT *testing.T) {
	trackedConfig, readError := os.ReadFile("../../configs/config.loopaware.yml")
	require.NoError(testingT, readError)
	values := map[string]string{
		"APP_ADDR": ":8080", "PUBLIC_BASE_URL": "https://loopaware.example", "TRUSTED_PROXY_CIDR": "192.168.96.0/20",
		"DB_DRIVER": "sqlite", "DB_DSN": "file::memory:", "SESSION_SECRET": "test-session",
		"TAUTH_TENANT_ID": "test-tenant", "TAUTH_JWT_SIGNING_KEY": "test-signing", "TAUTH_SESSION_COOKIE_NAME": "test-cookie",
		"PINGUIN_ADDR": "localhost:50051", "PINGUIN_TENANT_API_KEY": "test-key",
	}
	lookup := func(name string) (string, bool) {
		value, exists := values[name]
		return value, exists
	}

	testingT.Run("tracked config loads with verification inputs only", func(testingT *testing.T) {
		config, loadError := serverconfig.LoadWithLookup("../../configs/config.loopaware.yml", lookup)
		require.NoError(testingT, loadError)
		require.Equal(testingT, "test-tenant", config.TauthTenantID)
		require.Equal(testingT, "test-signing", config.TauthSigningKey)
		require.Equal(testingT, "test-cookie", config.TauthSessionCookieName)
	})

	testingT.Run("removed service address is rejected", func(testingT *testing.T) {
		obsoleteConfig := strings.Replace(string(trackedConfig), "  tauth:\n", "  tauth:\n    base_url: \"http://tauth.example\"\n", 1)
		configPath := filepath.Join(testingT.TempDir(), "config.yml")
		require.NoError(testingT, os.WriteFile(configPath, []byte(obsoleteConfig), 0o600))
		_, loadError := serverconfig.LoadWithLookup(configPath, lookup)
		require.ErrorContains(testingT, loadError, "base_url")
	})
}
