package serverconfig_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/MarkoPoloResearchLab/loopaware/internal/serverconfig"
)

const billingSection = `
billing:
  environment: sandbox
  api_key: "test-api-key"
  client_token: "test-client-token"
  customer_portal_url: "https://portal.example/cpl_1"
  price_ids:
    pro: pri_pro
    business: pri_business
    business_founding: pri_founding
`

func TestBillingConfigurationIsOptionalAndComplete(testingT *testing.T) {
	trackedConfig, readError := os.ReadFile("../../configs/config.loopaware.yml")
	require.NoError(testingT, readError)
	load := func(section string) (serverconfig.Config, error) {
		configPath := filepath.Join(testingT.TempDir(), "config.yml")
		require.NoError(testingT, os.WriteFile(configPath, append(trackedConfig, section...), 0o600))
		return serverconfig.LoadWithLookup(configPath, func(name string) (string, bool) {
			values := map[string]string{"TRUSTED_PROXY_CIDR": "192.168.96.0/20", "PUBLIC_BASE_URL": "https://loopaware.example"}
			if value, exists := values[name]; exists {
				return value, true
			}
			return "test-value", true
		})
	}

	withoutBilling, loadError := load("")
	require.NoError(testingT, loadError)
	require.Nil(testingT, withoutBilling.Billing)

	withBilling, loadError := load(billingSection)
	require.NoError(testingT, loadError)
	require.Equal(testingT, "pri_founding", withBilling.Billing.PriceIDs.BusinessFounding)

	for fieldPath, line := range map[string]string{
		"billing.api_key":                     `  api_key: "test-api-key"`,
		"billing.customer_portal_url":         `  customer_portal_url: "https://portal.example/cpl_1"`,
		"billing.price_ids.business_founding": "    business_founding: pri_founding",
	} {
		_, loadError := load(strings.Replace(billingSection, line+"\n", "", 1))
		require.ErrorIs(testingT, loadError, serverconfig.ErrMissingRequired)
		require.ErrorContains(testingT, loadError, fieldPath)
	}

	_, loadError = load(strings.Replace(billingSection, "environment: sandbox", "environment: production", 1))
	require.NoError(testingT, loadError)
	for _, environment := range []string{"Sandbox", `" sandbox "`, "staging"} {
		_, loadError := load(strings.Replace(billingSection, "environment: sandbox", "environment: "+environment, 1))
		require.ErrorIs(testingT, loadError, serverconfig.ErrInvalidBillingEnvironment)
	}
}
