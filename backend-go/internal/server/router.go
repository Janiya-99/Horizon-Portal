package server

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/config"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/accounting"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/candidates"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/employers"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/identity"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/jobs"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/matching"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/ops"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/storage"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/aiclient"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/repository/db"
)

// Dependencies bundles the initialized infrastructure clients needed to build the Fiber router.
type Dependencies struct {
	Config      *config.Config
	Pool        *pgxpool.Pool
	Queries     *db.Queries
	Storage     storage.Client
	RiverClient *river.Client[pgx.Tx]
	AI          aiclient.Client
}

// NewApp builds the Fiber v2 application with middleware, uniform error handling, and all Pathway A routes.
func NewApp(deps Dependencies) *fiber.App {
	app := fiber.New(fiber.Config{
		AppName:      "Horizon Portal Core API",
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		ErrorHandler: httperr.FiberErrorHandler,
	})

	app.Use(recover.New())
	app.Use(logger.New())
	app.Use(cors.New(cors.Config{
		AllowOrigins: deps.Config.CORSAllowOrigins,
		AllowHeaders: "Origin, Content-Type, Accept, Authorization",
		AllowMethods: "GET, POST, PUT, PATCH, DELETE, OPTIONS",
	}))

	tokens := identity.NewTokenManager(
		deps.Config.JWTSecret,
		deps.Config.JWTIssuer,
		time.Duration(deps.Config.JWTAccessTTLMinutes)*time.Minute,
	)

	requireAuth := identity.RequireAuth(tokens, deps.Queries)

	aiClient := deps.AI
	if aiClient == nil {
		aiClient = aiclient.NewHTTPClient(deps.Config.AIServiceURL, deps.Config.InternalAPIKey)
	}

	healthHandler := ops.NewHealthHandler(deps.Pool, deps.Storage)
	identityHandler := identity.NewHandler(identity.NewService(deps.Pool, deps.Queries, tokens))
	storageHandler := storage.NewHandler(deps.Storage, identity.ExtractUserID)

	candidatesService := candidates.NewService(deps.Pool, deps.Queries, deps.Storage, deps.RiverClient)
	candidatesHandler := candidates.NewHandler(candidatesService)

	matchingEngine := matching.NewEngine(deps.Queries, aiClient)
	matchingHandler := matching.NewHandler(matchingEngine)

	employersService := employers.NewService(deps.Queries, deps.Storage)
	employersHandler := employers.NewHandler(employersService)

	jobsService := jobs.NewService(deps.Pool, deps.Queries, employersService, deps.RiverClient)
	jobsHandler := jobs.NewHandler(jobsService)

	accountingService := accounting.NewService(deps.Queries)
	accountingHandler := accounting.NewHandler(accountingService)

	// Operational health endpoints
	app.Get("/health/live", healthHandler.Live)
	app.Get("/health/ready", healthHandler.Ready)

	v1 := app.Group("/api/v1")

	// Auth & Identity
	auth := v1.Group("/auth")
	auth.Post("/register", identityHandler.Register)
	auth.Post("/login", identityHandler.Login)
	auth.Get("/me", requireAuth, identityHandler.Me)

	// Private Object Storage
	storageGroup := v1.Group("/storage", requireAuth)
	storageGroup.Post("/presign-upload", storageHandler.PresignUpload)

	// Candidate Portal
	candidateGroup := v1.Group("/candidate", requireAuth, identity.RequireRoles("CANDIDATE"))
	candidateGroup.Post("/cv/confirm-upload", candidatesHandler.ConfirmUpload)
	candidateGroup.Get("/profile", candidatesHandler.GetProfile)
	candidateGroup.Put("/profile/confirm-review", candidatesHandler.ConfirmReview)
	candidateGroup.Get("/opportunities", matchingHandler.ListOpportunities)
	candidateGroup.Post("/opportunities/:id/verify-active", matchingHandler.VerifyActive)

	// Employer Portal
	employerGroup := v1.Group("/employer", requireAuth, identity.RequireRoles("EMPLOYER"))
	employerGroup.Post("/register", employersHandler.Register)
	employerGroup.Post("/jobs", jobsHandler.CreateDirectJob)
	employerGroup.Get("/applications", employersHandler.ListApplications)

	// Admin Operations
	adminGroup := v1.Group("/admin", requireAuth, identity.RequireRoles("ADMIN"))
	adminGroup.Get("/employers", employersHandler.ListForAdmin)
	adminGroup.Patch("/employers/:id/verify", employersHandler.Verify)
	adminGroup.Post("/accounting/periods", accountingHandler.CreatePeriod)
	adminGroup.Get("/accounting/trial-balance", accountingHandler.TrialBalance)

	return app
}

