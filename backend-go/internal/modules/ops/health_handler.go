// Package ops provides operational health and readiness HTTP handlers.
package ops

import (
	"context"
	"net/http"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/storage"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
)

// DBPinger checks PostgreSQL connectivity.
type DBPinger interface {
	Ping(ctx context.Context) error
}

// HealthHandler exposes /health/live and /health/ready endpoints.
type HealthHandler struct {
	db      DBPinger
	storage storage.Client
}

// NewHealthHandler constructs a HealthHandler.
func NewHealthHandler(db DBPinger, storageClient storage.Client) *HealthHandler {
	return &HealthHandler{
		db:      db,
		storage: storageClient,
	}
}

// Live handles GET /health/live.
func (h *HealthHandler) Live(c *fiber.Ctx) error {
	return c.Status(http.StatusOK).JSON(fiber.Map{
		"status": "ok",
	})
}

// Ready handles GET /health/ready.
func (h *HealthHandler) Ready(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(c.UserContext(), 5*time.Second)
	defer cancel()

	if h.db == nil {
		return httperr.New(http.StatusServiceUnavailable, "DB_UNAVAILABLE", "database pool is not initialized")
	}
	if err := h.db.Ping(ctx); err != nil {
		return httperr.Wrap(http.StatusServiceUnavailable, "DB_UNHEALTHY", "postgresql readiness check failed", err)
	}

	if h.storage == nil {
		return httperr.New(http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "object storage client is not initialized")
	}
	if err := h.storage.CheckBuckets(ctx, h.storage.BucketCVs(), h.storage.BucketDocs()); err != nil {
		return httperr.Wrap(http.StatusServiceUnavailable, "STORAGE_UNHEALTHY", "minio private bucket readiness check failed", err)
	}

	return c.Status(http.StatusOK).JSON(fiber.Map{
		"status":  "ready",
		"db":      "ok",
		"storage": "ok",
	})
}

