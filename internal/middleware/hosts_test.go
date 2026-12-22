package middleware

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestTrustedHosts(t *testing.T) {
	cases := []struct {
		allowed string
		host    string
		want    int
	}{
		{"", "192.168.1.20:9090", fiber.StatusOK},
		{"", "10.0.0.5", fiber.StatusOK},
		{"", "[::1]:9090", fiber.StatusOK},
		{"", "[fd00::12]:9090", fiber.StatusOK},
		{"", "localhost:9090", fiber.StatusOK},
		{"", "app.localhost", fiber.StatusOK},
		{"", "nas:9090", fiber.StatusOK},
		{"", "unraid.local", fiber.StatusOK},
		{"", "server.lan:9090", fiber.StatusOK},
		{"", "media.home.arpa", fiber.StatusOK},
		{"", "docker.internal", fiber.StatusOK},
		{"", "NAS.LAN.", fiber.StatusOK},
		{"", "attacker.example", fiber.StatusForbidden},
		{"", "rebind.attacker.example:9090", fiber.StatusForbidden},
		{"", "local.attacker.example", fiber.StatusForbidden},
		{"", "attacker-lan.example", fiber.StatusForbidden},
		{"blockbusterr.example.com", "blockbusterr.example.com", fiber.StatusOK},
		{"blockbusterr.example.com", "Blockbusterr.Example.com:443", fiber.StatusOK},
		{"blockbusterr.example.com", "other.example.com", fiber.StatusForbidden},
		{" a.example.com , *.ts.net ", "nas.tail1234.ts.net", fiber.StatusOK},
		{"*.ts.net", "ts.net.attacker.example", fiber.StatusForbidden},
		{"*", "anything.example", fiber.StatusOK},
	}

	for _, tc := range cases {
		app := fiber.New()
		app.Use(TrustedHosts(tc.allowed))
		app.Get("/", func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })

		req := httptest.NewRequest(fiber.MethodGet, "/", nil)
		req.Host = tc.host
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != tc.want {
			t.Errorf("allowed=%q host=%q: status %d, want %d", tc.allowed, tc.host, resp.StatusCode, tc.want)
		}
	}
}
