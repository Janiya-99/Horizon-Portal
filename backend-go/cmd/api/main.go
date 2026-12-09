package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/config"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/database"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/candidates"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/jobs"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/matching"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/modules/storage"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/aiclient"
	platformjobs "github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/jobs"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/repository/db"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/server"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	pool, err := database.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect database: %v", err)
	}
	defer pool.Close()

	s3Client, err := storage.NewS3Client(ctx, cfg)
	if err != nil {
		log.Fatalf("init s3 client: %v", err)
	}
	storageService := storage.NewService(s3Client, cfg.MinIOBucketCVs, cfg.MinIOBucketDocs)
	queries := db.New(pool)
	aiClient := aiclient.NewHTTPClient(cfg.AIServiceURL, cfg.InternalAPIKey)
	matchingEngine := matching.NewEngine(queries, aiClient)

	workers := river.NewWorkers()
	river.AddWorker(workers, &jobs.GenerateJobEmbeddingWorker{AI: aiClient})
	river.AddWorker(workers, &jobs.VacancyMaintenanceWorker{Queries: queries, AI: aiClient})
	river.AddWorker(workers, &candidates.ParseCVWorker{AI: aiClient})
	river.AddWorker(workers, &matching.MatchCandidateWorker{Engine: matchingEngine})

	periodicJobs := []*river.PeriodicJob{
		river.NewPeriodicJob(
			river.PeriodicInterval(4*time.Hour),
			func() (river.JobArgs, *river.InsertOpts) {
				return platformjobs.VacancyMaintenanceArgs{}, nil
			},
			&river.PeriodicJobOpts{RunOnStart: false},
		),
	}

	riverClient, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 10},
		},
		Workers:      workers,
		PeriodicJobs: periodicJobs,
	})
	if err != nil {
		log.Fatalf("create river client: %v", err)
	}

	if err := riverClient.Start(ctx); err != nil {
		log.Fatalf("start river client: %v", err)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = riverClient.Stop(shutdownCtx)
	}()

	app := server.NewApp(server.Dependencies{
		Config:      cfg,
		Pool:        pool,
		Queries:     queries,
		Storage:     storageService,
		RiverClient: riverClient,
		AI:          aiClient,
	})

	go func() {
		<-ctx.Done()
		_ = app.Shutdown()
	}()

	log.Printf("Horizon Portal Go Core API listening on :%s", cfg.Port)
	if err := app.Listen(":" + cfg.Port); err != nil {
		log.Fatalf("fiber listen: %v", err)
	}
}
