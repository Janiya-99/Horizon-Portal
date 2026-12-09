package storage

import (
	"net/http"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
)

// AuthUserIDExtractor extracts the authenticated user ID from Fiber context locals.
type AuthUserIDExtractor func(*fiber.Ctx) (uuid.UUID, error)

// Handler exposes HTTP endpoints for private object storage presigning.
type Handler struct {
	service   Client
	getUserID AuthUserIDExtractor
}

// NewHandler constructs a storage HTTP handler.
func NewHandler(service Client, getUserID AuthUserIDExtractor) *Handler {
	return &Handler{
		service:   service,
		getUserID: getUserID,
	}
}

// PresignUpload handles POST /api/v1/storage/presign-upload.
func (h *Handler) PresignUpload(c *fiber.Ctx) error {
	userID, err := h.getUserID(c)
	if err != nil {
		return err
	}

	var req PresignUploadRequest
	if err := c.BodyParser(&req); err != nil {
		return httperr.New(http.StatusBadRequest, "INVALID_JSON", "request body must be valid JSON")
	}

	resp, err := h.service.PresignUpload(c.UserContext(), userID, req)
	if err != nil {
		return err
	}

	return c.Status(http.StatusOK).JSON(resp)
}

