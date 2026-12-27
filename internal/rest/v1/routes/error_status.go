package routes

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/mahcks/blockbusterr/internal/integrations"
)

// integrationErrorStatus maps a failed call to Radarr, Sonarr, or Trakt to an
// HTTP status: missing or wrong settings are the caller's to fix (400), an item that
// already exists is a conflict (409), and anything else is the other
// service's failure (502), not Blockbusterr's.
func integrationErrorStatus(err error) int {
	switch {
	case errors.Is(err, integrations.ErrNotConfigured), errors.Is(err, integrations.ErrWrongApp):
		return fiber.StatusBadRequest
	case integrations.IsDuplicateError(err):
		return fiber.StatusConflict
	default:
		return fiber.StatusBadGateway
	}
}

// errNotFound marks a configuration update that targeted a missing item.
var errNotFound = errors.New("not found")

// configUpdateStatus maps a failed configuration update to an HTTP status.
func configUpdateStatus(err error) int {
	if errors.Is(err, errNotFound) {
		return fiber.StatusNotFound
	}
	return fiber.StatusInternalServerError
}
