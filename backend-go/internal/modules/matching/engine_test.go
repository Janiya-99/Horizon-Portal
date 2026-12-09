package matching

import "testing"

func TestScoreMatch_HardWorkPreferenceFilter(t *testing.T) {
	score, expl, eligible := ScoreMatch(MatchInput{
		CandidateWorkPref: "CONTRACT",
		JobEmploymentType: "FULL_TIME",
		VectorSimilarity:  0.99,
	})
	if eligible || score != 0 || expl.WorkPreferenceFit {
		t.Fatalf("expected ineligible match when work_preference mismatches, got score=%v eligible=%v", score, eligible)
	}
}

func TestScoreMatch_HybridCompositeAndExplanation(t *testing.T) {
	score, expl, eligible := ScoreMatch(MatchInput{
		CandidateWorkPref: "BOTH",
		CandidateDistrict: "Colombo",
		CandidateExpYears: 4.0,
		CandidateSkills:   []string{"Go", "PostgreSQL", "Docker"},
		CandidateOccCodes: []OccupationCode{{Code: "2512", Title: "Software Developers"}},
		JobEmploymentType: "FULL_TIME",
		JobLocation:       "Colombo 03",
		JobRequiredSkills: []string{"Go", "PostgreSQL", "Kubernetes"},
		JobOccCodes:       []OccupationCode{{Code: "2512", Title: "Software Developers"}},
		VectorSimilarity:  0.90,
		FTSRank:           0.80,
	})
	if !eligible {
		t.Fatal("expected eligible match")
	}
	if score < MatchThreshold {
		t.Fatalf("expected score >= %.2f, got %.4f", MatchThreshold, score)
	}
	if len(expl.MatchedSkills) != 2 || len(expl.MissingSkills) != 1 {
		t.Fatalf("unexpected skill breakdown: matched=%v missing=%v", expl.MatchedSkills, expl.MissingSkills)
	}
	if !expl.OccupationMatch || !expl.LocationFit || !expl.WorkPreferenceFit {
		t.Fatalf("expected occupation, location, and work preference fits true: %+v", expl)
	}
	if expl.SummaryReason == "" {
		t.Fatal("expected non-empty summary_reason")
	}
}

