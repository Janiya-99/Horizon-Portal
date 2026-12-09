package jobs

import (
	"net/http"

	"github.com/gofiber/fiber/v2"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/identity"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
)

// Handler exposes HTTP endpoints for employer job postings.
type Handler struct {
	service *Service
}

// NewHandler constructs a jobs HTTP Handler.
func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

// CreateDirectJob handles POST /api/v1/employer/jobs.
func (h *Handler) CreateDirectJob(c *fiber.Ctx) error {
	userID, err := identity.ExtractUserID(c)
	if err != nil {
		return err
	}

	var req CreateDirectJobRequest
	if err := c.BodyParser(&req); err != nil {
		return httperr.New(http.StatusBadRequest, "INVALID_JSON", "request body must be valid JSON")
	}

	job, err := h.service.CreateDirectJob(c.UserContext(), userID, req)
	if err != nil {
		return err
	}
	return c.Status(http.StatusCreated).JSON(job)
}

