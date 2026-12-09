package candidates

import (
	"context"

	"github.com/riverqueue/river"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/aiclient"
	platformjobs "github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/jobs"
)

// ParseCVWorker executes River jobs that send raw CVs to Python /internal/ai/parse-cv.
type ParseCVWorker struct {
	river.WorkerDefaults[platformjobs.ParseCVArgs]
	AI aiclient.Client
}

// Work calls the Python AI service to extract CV fields, redact PII, and generate the standardized PDF.
func (w *ParseCVWorker) Work(ctx context.Context, job *river.Job[platformjobs.ParseCVArgs]) error {
	return w.AI.ParseCV(ctx, job.Args.CandidateProfileID, job.Args.RawCVS3Key)
}

