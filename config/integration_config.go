package config

import (
	"os"
	"strings"
)

const (
	IntegrationWebsiteBaseURLEnvKey = "INTEGRATION_WEBSITE_BASE_URL"

	DefaultIntegrationWebsiteBaseURL = "https://bontangkota.archive.bps.go.id"
	DefaultIntegrationWebsiteReferer = "/backend/index.php/dataDynamic/menu/id/2"

	DefaultDynamicWebsiteBaseURL = "https://web-be.apps.bps.go.id"
)

type IntegrationConfig struct {
	WebsiteBaseURL        string
	WebsiteReferer        string
	DynamicWebsiteBaseURL string
}

func LoadIntegrationConfig() (*IntegrationConfig, error) {
	baseURL := strings.TrimSpace(os.Getenv(IntegrationWebsiteBaseURLEnvKey))
	if baseURL == "" {
		baseURL = DefaultIntegrationWebsiteBaseURL
	}

	dynamicWebsiteBaseURL := strings.TrimSpace(os.Getenv("INTEGRATION_DYNAMIC_WEBSITE_BASE_URL"))
	if dynamicWebsiteBaseURL == "" {
		dynamicWebsiteBaseURL = DefaultDynamicWebsiteBaseURL
	}

	referer := strings.TrimRight(baseURL, "/") + DefaultIntegrationWebsiteReferer

	return &IntegrationConfig{
		WebsiteBaseURL:        baseURL,
		WebsiteReferer:        referer,
		DynamicWebsiteBaseURL: dynamicWebsiteBaseURL,
	}, nil
}
