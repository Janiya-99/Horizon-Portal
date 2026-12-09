package identity

import (
	"net/http"

	"github.com/gofiber/fiber/v2"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
)

// Handler exposes HTTP endpoints for authentication and user profile inspection.
type Handler struct {
	service *Service
}

// NewHandler constructs an identity HTTP Handler.
func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

// Register handles POST /api/v1/auth/register.
func (h *Handler) Register(c *fiber.Ctx) error {
	var req RegisterRequest
	if err := c.BodyParser(&req); err != nil {
		return httperr.New(http.StatusBadRequest, "INVALID_JSON", "request body must be valid JSON")
	}

	resp, err := h.service.Register(c.UserContext(), req)
	if err != nil {
		return err
	}
	return c.Status(http.StatusCreated).JSON(resp)
}

// Login handles POST /api/v1/auth/login.
func (h *Handler) Login(c *fiber.Ctx) error {
	var req LoginRequest
	if err := c.BodyParser(&req); err != nil {
		return httperr.New(http.StatusBadRequest, "INVALID_JSON", "request body must be valid JSON")
	}

	resp, err := h.service.Login(c.UserContext(), req)
	if err != nil {
		return err
	}
	return c.Status(http.StatusOK).JSON(resp)
}

// Me handles GET /api/v1/auth/me.
func (h *Handler) Me(c *fiber.Ctx) error {
	userID, err := ExtractUserID(c)
	if err != nil {
		return err
	}

	resp, err := h.service.Me(c.UserContext(), userID)
	if err != nil {
		return err
	}
	return c.Status(http.StatusOK).JSON(resp)
}

