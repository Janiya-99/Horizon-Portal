package identity

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/repository/db"
)

const (
	localUserIDKey      = "auth_user_id"
	localPrimaryRoleKey = "auth_primary_role"
)

// RequireAuth validates the Bearer JWT and verifies the user is active and not soft-deleted.
func RequireAuth(tokens *TokenManager, queries *db.Queries) fiber.Handler {
	return func(c *fiber.Ctx) error {
		authHeader := strings.TrimSpace(c.Get("Authorization"))
		if authHeader == "" || !strings.HasPrefix(authHeader, "Bearer ") {
			return httperr.New(http.StatusUnauthorized, "MISSING_TOKEN", "authorization bearer token is required")
		}

		rawToken := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
		claims, err := tokens.ParseAccessToken(rawToken)
		if err != nil {
			return httperr.New(http.StatusUnauthorized, "INVALID_TOKEN", "access token is invalid or expired")
		}

		userUUID, err := uuid.Parse(claims.UserID)
		if err != nil {
			return httperr.New(http.StatusUnauthorized, "INVALID_TOKEN", "invalid user identifier in token")
		}

		user, err := queries.GetUserByID(c.UserContext(), pgtype.UUID{Bytes: userUUID, Valid: true})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return httperr.New(http.StatusUnauthorized, "USER_NOT_FOUND", "authenticated user does not exist or is deactivated")
			}
			return httperr.Wrap(http.StatusInternalServerError, "AUTH_LOOKUP_FAILED", "failed to verify authenticated user", err)
		}

		if !user.IsActive || user.DeletedAt.Valid {
			return httperr.New(http.StatusForbidden, "USER_INACTIVE", "user account is inactive")
		}

		c.Locals(localUserIDKey, userUUID)
		c.Locals(localPrimaryRoleKey, user.PrimaryRole)
		return c.Next()
	}
}

// RequireRoles enforces that the authenticated user's primary_role matches one of the allowed roles.
func RequireRoles(roles ...string) fiber.Handler {
	allowed := make(map[string]struct{}, len(roles))
	for _, r := range roles {
		allowed[r] = struct{}{}
	}

	return func(c *fiber.Ctx) error {
		role, _ := c.Locals(localPrimaryRoleKey).(string)
		if role == "" {
			return httperr.New(http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
		}
		if _, ok := allowed[role]; !ok {
			return httperr.New(http.StatusForbidden, "FORBIDDEN_ROLE", "insufficient permissions for this resource")
		}
		return c.Next()
	}
}

// ExtractUserID retrieves the authenticated user UUID from Fiber context locals.
func ExtractUserID(c *fiber.Ctx) (uuid.UUID, error) {
	id, ok := c.Locals(localUserIDKey).(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, httperr.New(http.StatusUnauthorized, "UNAUTHORIZED", "authenticated user context is missing")
	}
	return id, nil
}

