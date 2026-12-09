package matching

import (
	"context"

	"github.com/riverqueue/river"

	platformjobs "github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/jobs"
)

// MatchCandidateWorker executes River jobs that score active vacancies for a confirmed candidate.
type MatchCandidateWorker struct {
	river.WorkerDefaults[platformjobs.MatchCandidateArgs]
	Engine *Engine
}

// Work runs the multi-signal hybrid matcher for the confirmed candidate profile.
func (w *MatchCandidateWorker) Work(ctx context.Context, job *river.Job[platformjobs.MatchCandidateArgs]) error {
	_, err := w.Engine.MatchCandidate(ctx, job.Args.CandidateProfileID)
	return err
}

