package jobs

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/aiclient"
	platformjobs "github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/jobs"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/repository/db"
)

// GenerateJobEmbeddingWorker calls Python /internal/ai/enrich-job for newly posted direct vacancies.
type GenerateJobEmbeddingWorker struct {
	river.WorkerDefaults[platformjobs.GenerateJobEmbeddingArgs]
	AI aiclient.Client
}

// Work executes the job enrichment and embedding generation call.
func (w *GenerateJobEmbeddingWorker) Work(ctx context.Context, job *river.Job[platformjobs.GenerateJobEmbeddingArgs]) error {
	return w.AI.EnrichJob(ctx, job.Args.JobListingID)
}

// AuthorizedFeedItem represents a Tier-1 Go JSON/API job feed item.
type AuthorizedFeedItem struct {
	CompanyName     string     `json:"company_name"`
	Title           string     `json:"title"`
	Description     string     `json:"description_clean"`
	RequiredSkills  []string   `json:"required_skills"`
	Location        string     `json:"location"`
	EmploymentType  string     `json:"employment_type"`
	SourceURL       string     `json:"source_url"`
	Deadline        *time.Time `json:"application_deadline,omitempty"`
}

// VacancyMaintenanceWorker runs every 4 hours to expire stale vacancies and trigger Tier-1/Tier-2 ingestion.
type VacancyMaintenanceWorker struct {
	river.WorkerDefaults[platformjobs.VacancyMaintenanceArgs]
	Queries            *db.Queries
	AI                 aiclient.Client
	AuthorizedFeedURLs []string
	ScrapeURLs         []string
	HTTPClient         *http.Client
}

// Work expires past-deadline listings and runs configured Tier-1 API feeds and Tier-2 Crawl4AI batches.
func (w *VacancyMaintenanceWorker) Work(ctx context.Context, _ *river.Job[platformjobs.VacancyMaintenanceArgs]) error {
	if _, err := w.Queries.ExpireStaleJobListings(ctx); err != nil {
		return err
	}

	if len(w.AuthorizedFeedURLs) > 0 {
		if err := w.ingestTier1Feeds(ctx); err != nil {
			return err
		}
	}

	if len(w.ScrapeURLs) > 0 && w.AI != nil {
		if err := w.AI.CrawlBatch(ctx, w.ScrapeURLs, "SCRAPED"); err != nil {
			return err
		}
	}

	return nil
}

func (w *VacancyMaintenanceWorker) ingestTier1Feeds(ctx context.Context) error {
	client := w.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}

	for _, feedURL := range w.AuthorizedFeedURLs {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}

		var items []AuthorizedFeedItem
		_ = json.NewDecoder(resp.Body).Decode(&items)
		resp.Body.Close()

		for _, item := range items {
			if strings.TrimSpace(item.Title) == "" || strings.TrimSpace(item.CompanyName) == "" {
				continue
			}
			company, err := w.Queries.CreateHiringCompany(ctx, db.CreateHiringCompanyParams{
				CompanyName:        strings.TrimSpace(item.CompanyName),
				HrContactEmail:     "feed@external.horizon.local",
				VerificationStatus: "UNVERIFIED",
			})
			if err != nil {
				continue
			}

			skillsJSON, _ := json.Marshal(nonNilSlice(item.RequiredSkills))
			dedup := ComputeDedupHash(item.Title, item.CompanyName, item.Location)
			empType := strings.ToUpper(strings.TrimSpace(item.EmploymentType))
			if empType == "" {
				empType = "FULL_TIME"
			}

			var deadline pgtype.Timestamptz
			if item.Deadline != nil {
				deadline = pgtype.Timestamptz{Time: *item.Deadline, Valid: true}
			}

			_, _ = w.Queries.UpsertPrioritizedJobListing(ctx, db.UpsertPrioritizedJobListingParams{
				HiringCompanyID:     company.ID,
				SourceType:          "AUTHORIZED_FEED",
				SourcePriority:      "AUTHORIZED_FEED",
				SourceUrl:           pgtype.Text{String: item.SourceURL, Valid: item.SourceURL != ""},
				DedupHash:           dedup,
				Title:               strings.TrimSpace(item.Title),
				DescriptionClean:    strings.TrimSpace(item.Description),
				RequiredSkills:      skillsJSON,
				OccupationCodes:     []byte("[]"),
				Location:            pgtype.Text{String: strings.TrimSpace(item.Location), Valid: item.Location != ""},
				EmploymentType:      empType,
				ApplicationDeadline: deadline,
			})
		}
	}
	return nil
}

