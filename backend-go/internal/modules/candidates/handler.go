package candidates

import (
	"net/http"

	"github.com/gofiber/fiber/v2"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/identity"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
)

// Handler exposes HTTP endpoints for candidate CV upload confirmation and review gate.
type Handler struct {
	service *Service
}

// NewHandler constructs a candidates HTTP Handler.
func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

// ConfirmUpload handles POST /api/v1/candidate/cv/confirm-upload.
func (h *Handler) ConfirmUpload(c *fiber.Ctx) error {
	userID, err := identity.ExtractUserID(c)
	if err != nil {
		return err
	}

	var req ConfirmUploadRequest
	if err := c.BodyParser(&req); err != nil {
		return httperr.New(http.StatusBadRequest, "INVALID_JSON", "request body must be valid JSON")
	}

	profile, err := h.service.ConfirmUpload(c.UserContext(), userID, req)
	if err != nil {
		return err
	}
	return c.Status(http.StatusOK).JSON(profile)
}

// GetProfile handles GET /api/v1/candidate/profile.
func (h *Handler) GetProfile(c *fiber.Ctx) error {
	userID, err := identity.ExtractUserID(c)
	if err != nil {
		return err
	}

	profile, err := h.service.GetProfile(c.UserContext(), userID)
	if err != nil {
		return err
	}
	return c.Status(http.StatusOK).JSON(profile)
}

// ConfirmReview handles PUT /api/v1/candidate/profile/confirm-review.
func (h *Handler) ConfirmReview(c *fiber.Ctx) error {
	userID, err := identity.ExtractUserID(c)
	if err != nil {
		return err
	}

	var req ConfirmReviewRequest
	if err := c.BodyParser(&req); err != nil {
		return httperr.New(http.StatusBadRequest, "INVALID_JSON", "request body must be valid JSON")
	}

	profile, err := h.service.ConfirmReview(c.UserContext(), userID, req)
	if err != nil {
		return err
	}
	return c.Status(http.StatusOK).JSON(profile)
}

