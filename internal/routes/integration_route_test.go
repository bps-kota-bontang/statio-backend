package routes

import (
	"net/http/httptest"
	"statio/internal/handlers"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestIntegrationRoutesPreserveLegacyAndRequireAdmin(t *testing.T) {
	for _, path := range []string{"/api/v1/integrations/import", "/api/v1/integrations/export", "/api/v1/integrations/import-dynamic"} {
		t.Run(path, func(t *testing.T) {
			app := fiber.New()
			app.Use(func(c *fiber.Ctx) error {
				c.Locals("roles", []string{"operator"})
				return c.Next()
			})
			RegisterIntegrationRoutes(app.Group("/api/v1"), handlers.NewIntegrationHandler(nil, nil))
			resp, err := app.Test(httptest.NewRequest("POST", path, nil))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != 403 {
				t.Fatalf("expected admin guard, got %d", resp.StatusCode)
			}
		})
	}
}

func TestDynamicImportRequiresFile(t *testing.T) {
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("roles", []string{"admin"})
		return c.Next()
	})
	RegisterIntegrationRoutes(app.Group("/api/v1"), handlers.NewIntegrationHandler(nil, nil))
	resp, err := app.Test(httptest.NewRequest("POST", "/api/v1/integrations/import-dynamic", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("expected missing file error, got %d", resp.StatusCode)
	}
}
