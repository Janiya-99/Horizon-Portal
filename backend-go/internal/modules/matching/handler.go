package matching

import (
	"net/http"
	"strconv"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/identity"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
)

// Handler exposes HTTP endpoints for candidate opportunities and pre-apply active verification.
type Handler struct {
	engine *Engine
}

// NewHandler constructs a matching HTTP Handler.
func NewHandler(engine *Engine) *Handler {
	return &Handler{engine: engine}
}

// ListOpportunities handles GET /api/v1/candidate/opportunities.
func (h *Handler) ListOpportunities(c *fiber.Ctx) error {
	userID, err := identity.ExtractUserID(c)
	if err != nil {
		return err
	}

	limit, _ := strconv.Atoi(c.Query("limit", "25"))
	offset, _ := strconv.Atoi(c.Query("offset", "0"))

	items, err := h.engine.ListCandidateOpportunities(c.UserContext(), userID, int32(limit), int32(offset))
	if err != nil {
		return err
	}
	return c.Status(http.StatusOK).JSON(fiber.Map{
		"opportunities": items,
	})
}

// VerifyActive handles POST /api/v1/candidate/opportunities/:id/verify-active.
func (h *Handler) VerifyActive(c *fiber.Ctx) error {
	userID, err := identity.ExtractUserID(c)
	if err != nil {
		return err
	}

	oppID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return httperr.New(http.StatusBadRequest, "INVALID_OPPORTUNITY_ID", "opportunity id must be a valid UUID")
	}

	isActive, reason, err := h.engine.VerifyOpportunityActive(c.UserContext(), userID, oppID)
	if err != nil {
		return err
	}
	return c.Status(http.StatusOK).JSON(fiber.Map{
		"is_active": isActive,
		"reason":    reason,
	})
}

