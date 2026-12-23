package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

const tauthNameFragment = "tauth"

func TestLoopAwareComposeStartupIsIndependentOfTAuth(testingT *testing.T) {
	for _, composePath := range []string{"docker-compose.yml", "docker-compose.computercat.yml", filepath.Join("tests", "docker-compose.yml")} {
		testingT.Run(composePath, func(testingT *testing.T) {
			composeDocument, readError := os.ReadFile(filepath.Join("..", "..", composePath))
			require.NoError(testingT, readError)
			var compose composeFile
			require.NoError(testingT, yaml.Unmarshal(composeDocument, &compose))

			inspectedServices := 0
			for serviceName := range compose.Services {
				if !strings.HasPrefix(serviceName, testLoopAwareService) {
					continue
				}
				inspectedServices++
				for dependencyName := range startupDependencies(testingT, compose, serviceName) {
					require.NotContains(testingT, dependencyName, tauthNameFragment, "%s startup reaches %s", serviceName, dependencyName)
				}
			}
			require.Equal(testingT, 2, inspectedServices)

			for serviceName, service := range compose.Services {
				if strings.Contains(serviceName, tauthNameFragment) {
					require.NotContains(testingT, service.OtherKeys, "healthcheck", "%s declares a TAuth health check", serviceName)
				}
			}
		})
	}
}

func TestIntegrationStackRunsWithoutTAuth(testingT *testing.T) {
	composeDocument, readError := os.ReadFile(filepath.Join("..", "..", "tests", "docker-compose.yml"))
	require.NoError(testingT, readError)
	var compose composeFile
	require.NoError(testingT, yaml.Unmarshal(composeDocument, &compose))
	for serviceName := range compose.Services {
		require.NotContains(testingT, serviceName, tauthNameFragment)
	}
}

func TestDeploymentManifestRequiresNoTAuthCapability(testingT *testing.T) {
	manifestDocument, readError := os.ReadFile(filepath.Join("..", "..", ".mprlab", "deploy", "resources.yml"))
	require.NoError(testingT, readError)
	var manifest any
	require.NoError(testingT, yaml.Unmarshal(manifestDocument, &manifest))
	capabilities := manifestCapabilities(manifest)
	require.NotEmpty(testingT, capabilities)
	for _, capability := range capabilities {
		require.NotContains(testingT, capability, tauthNameFragment)
	}
}

func startupDependencies(testingT *testing.T, compose composeFile, serviceName string) map[string]struct{} {
	testingT.Helper()
	visited := map[string]struct{}{}
	pending := []string{serviceName}
	for len(pending) > 0 {
		currentName := pending[0]
		pending = pending[1:]
		service, exists := compose.Services[currentName]
		require.True(testingT, exists, "undefined service %s", currentName)
		for _, dependencyName := range declaredDependencies(testingT, service.DependsOn) {
			if _, seen := visited[dependencyName]; !seen {
				visited[dependencyName] = struct{}{}
				pending = append(pending, dependencyName)
			}
		}
	}
	return visited
}

func declaredDependencies(testingT *testing.T, node yaml.Node) []string {
	testingT.Helper()
	var dependencyNames []string
	switch node.Kind {
	case 0:
	case yaml.SequenceNode:
		require.NoError(testingT, node.Decode(&dependencyNames))
	case yaml.MappingNode:
		var conditions map[string]any
		require.NoError(testingT, node.Decode(&conditions))
		for dependencyName := range conditions {
			dependencyNames = append(dependencyNames, dependencyName)
		}
	default:
		require.Fail(testingT, "unsupported depends_on shape")
	}
	return dependencyNames
}

func manifestCapabilities(value any) []string {
	var capabilities []string
	switch typedValue := value.(type) {
	case map[string]any:
		for key, child := range typedValue {
			if capability, isText := child.(string); isText && key == "capability" {
				capabilities = append(capabilities, capability)
				continue
			}
			capabilities = append(capabilities, manifestCapabilities(child)...)
		}
	case []any:
		for _, child := range typedValue {
			capabilities = append(capabilities, manifestCapabilities(child)...)
		}
	}
	return capabilities
}
