package accounting

import (
	"net/http"

	"github.com/gofiber/fiber/v2"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
)

// Handler exposes admin HTTP endpoints for accounting periods and trial balance.
type Handler struct {
	service *Service
}

// NewHandler constructs an accounting HTTP Handler.
func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

// CreatePeriod handles POST /api/v1/admin/accounting/periods.
func (h *Handler) CreatePeriod(c *fiber.Ctx) error {
	var req CreatePeriodRequest
	if err := c.BodyParser(&req); err != nil {
		return httperr.New(http.StatusBadRequest, "INVALID_JSON", "request body must be valid JSON")
	}

	period, err := h.service.CreatePeriod(c.UserContext(), req)
	if err != nil {
		return err
	}
	return c.Status(http.StatusCreated).JSON(period)
}

// TrialBalance handles GET /api/v1/admin/accounting/trial-balance.
func (h *Handler) TrialBalance(c *fiber.Ctx) error {
	tb, err := h.service.GetTrialBalance(c.UserContext())
	if err != nil {
		return err
	}
	return c.Status(http.StatusOK).JSON(tb)
}

