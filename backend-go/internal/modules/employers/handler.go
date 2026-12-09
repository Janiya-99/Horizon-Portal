package employers

import (
	"net/http"
	"strconv"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/identity"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
)

// Handler exposes HTTP endpoints for employers and admin employer verification.
type Handler struct {
	service *Service
}

// NewHandler constructs an employers HTTP Handler.
func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

// Register handles POST /api/v1/employer/register.
func (h *Handler) Register(c *fiber.Ctx) error {
	userID, err := identity.ExtractUserID(c)
	if err != nil {
		return err
	}

	var req RegisterCompanyRequest
	if err := c.BodyParser(&req); err != nil {
		return httperr.New(http.StatusBadRequest, "INVALID_JSON", "request body must be valid JSON")
	}

	company, err := h.service.RegisterCompany(c.UserContext(), userID, req)
	if err != nil {
		return err
	}
	return c.Status(http.StatusCreated).JSON(company)
}

// Verify handles PATCH /api/v1/admin/employers/:id/verify.
func (h *Handler) Verify(c *fiber.Ctx) error {
	companyID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return httperr.New(http.StatusBadRequest, "INVALID_COMPANY_ID", "company id must be a valid UUID")
	}

	var req VerifyCompanyRequest
	if err := c.BodyParser(&req); err != nil {
		return httperr.New(http.StatusBadRequest, "INVALID_JSON", "request body must be valid JSON")
	}

	company, err := h.service.VerifyCompany(c.UserContext(), companyID, req.VerificationStatus)
	if err != nil {
		return err
	}
	return c.Status(http.StatusOK).JSON(company)
}

// ListForAdmin handles GET /api/v1/admin/employers.
func (h *Handler) ListForAdmin(c *fiber.Ctx) error {
	status := c.Query("verification_status")
	limit, _ := strconv.Atoi(c.Query("limit", "25"))
	offset, _ := strconv.Atoi(c.Query("offset", "0"))

	items, err := h.service.ListCompaniesForAdmin(c.UserContext(), status, int32(limit), int32(offset))
	if err != nil {
		return err
	}
	return c.Status(http.StatusOK).JSON(fiber.Map{
		"employers": items,
	})
}

// ListApplications handles GET /api/v1/employer/applications.
func (h *Handler) ListApplications(c *fiber.Ctx) error {
	userID, err := identity.ExtractUserID(c)
	if err != nil {
		return err
	}

	limit, _ := strconv.Atoi(c.Query("limit", "25"))
	offset, _ := strconv.Atoi(c.Query("offset", "0"))

	apps, err := h.service.ListDispatchedApplications(c.UserContext(), userID, int32(limit), int32(offset))
	if err != nil {
		return err
	}
	return c.Status(http.StatusOK).JSON(fiber.Map{
		"applications": apps,
	})
}

