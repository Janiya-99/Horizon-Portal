package identity

import (
	"context"
	"errors"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/repository/db"
)

var (
	emailRegex     = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	phoneE164Regex = regexp.MustCompile(`^\+[1-9][0-9]{1,14}$`)
)

// RegisterRequest is the payload for POST /api/v1/auth/register.
type RegisterRequest struct {
	Email       string `json:"email"`
	PhoneE164   string `json:"phone_e164"`
	Password    string `json:"password"`
	PrimaryRole string `json:"primary_role"`
	FullName    string `json:"full_name"`
}

// LoginRequest is the payload for POST /api/v1/auth/login.
type LoginRequest struct {
	Identifier string `json:"identifier"`
	Email      string `json:"email"`
	PhoneE164  string `json:"phone_e164"`
	Password   string `json:"password"`
}

// UserSummary represents public user fields returned after auth.
type UserSummary struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	PhoneE164   string    `json:"phone_e164"`
	PrimaryRole string    `json:"primary_role"`
	IsActive    bool      `json:"is_active"`
}

// AuthResponse returns a signed JWT access token and user summary.
type AuthResponse struct {
	AccessToken      string      `json:"access_token"`
	TokenType        string      `json:"token_type"`
	ExpiresInSeconds int         `json:"expires_in_seconds"`
	User             UserSummary `json:"user"`
}

// MeResponse returns authenticated user profile, settings, subscription phase, and role profile status.
type MeResponse struct {
	User              UserSummary       `json:"user"`
	Settings          *SettingsSummary  `json:"settings,omitempty"`
	Subscription      *SubSummary       `json:"subscription,omitempty"`
	RoleProfileStatus map[string]string `json:"role_profile_status"`
}

// SettingsSummary summarizes user notification and visibility settings.
type SettingsSummary struct {
	NotifySMS         bool   `json:"notify_sms"`
	NotifyEmail       bool   `json:"notify_email"`
	NotifyJobMatches  bool   `json:"notify_job_matches"`
	ProfileVisibility string `json:"profile_visibility"`
	PreferredLanguage string `json:"preferred_language"`
}

// SubSummary summarizes the active 3-phase subscription lifecycle.
type SubSummary struct {
	BillingPhase        string     `json:"billing_phase"`
	TrialEndsAt         *time.Time `json:"trial_ends_at,omitempty"`
	IntroEndsAt         *time.Time `json:"intro_ends_at,omitempty"`
	CurrentPeriodEndsAt time.Time  `json:"current_period_ends_at"`
	RemainingDays       int        `json:"remaining_days"`
	AutoRenew           bool       `json:"auto_renew"`
}

// Service implements authentication, RBAC, and Month-1 trial initialization.
type Service struct {
	pool    *pgxpool.Pool
	queries *db.Queries
	tokens  *TokenManager
}

// NewService constructs an identity Service.
func NewService(pool *pgxpool.Pool, queries *db.Queries, tokens *TokenManager) *Service {
	return &Service{
		pool:    pool,
		queries: queries,
		tokens:  tokens,
	}
}

// Register creates a user, default settings, Month-1 TRIAL_FREE subscription, and candidate profile atomically.
func (s *Service) Register(ctx context.Context, req RegisterRequest) (*AuthResponse, error) {
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	req.PhoneE164 = strings.TrimSpace(req.PhoneE164)
	req.PrimaryRole = strings.ToUpper(strings.TrimSpace(req.PrimaryRole))
	req.FullName = strings.TrimSpace(req.FullName)

	if !emailRegex.MatchString(req.Email) {
		return nil, httperr.New(http.StatusBadRequest, "INVALID_EMAIL", "a valid email address is required")
	}
	if !phoneE164Regex.MatchString(req.PhoneE164) {
		return nil, httperr.New(http.StatusBadRequest, "INVALID_PHONE", "phone_e164 must be in E.164 format (e.g. +94771234567)")
	}
	switch req.PrimaryRole {
	case "CANDIDATE", "EMPLOYER", "AGENT":
	default:
		return nil, httperr.New(http.StatusBadRequest, "INVALID_ROLE", "primary_role must be CANDIDATE, EMPLOYER, or AGENT")
	}
	if req.PrimaryRole == "CANDIDATE" && req.FullName == "" {
		return nil, httperr.New(http.StatusBadRequest, "FULL_NAME_REQUIRED", "full_name is required when primary_role is CANDIDATE")
	}

	passwordHash, err := HashPassword(req.Password)
	if err != nil {
		return nil, httperr.New(http.StatusBadRequest, "WEAK_PASSWORD", err.Error())
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "TX_BEGIN_FAILED", "failed to start registration transaction", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	qtx := s.queries.WithTx(tx)

	user, err := qtx.CreateUser(ctx, db.CreateUserParams{
		Email:        req.Email,
		PhoneE164:    req.PhoneE164,
		PasswordHash: passwordHash,
		PrimaryRole:  req.PrimaryRole,
		IsActive:     true,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, httperr.New(http.StatusConflict, "USER_ALREADY_EXISTS", "an account with this email or phone number already exists")
		}
		return nil, httperr.Wrap(http.StatusInternalServerError, "USER_CREATE_FAILED", "failed to create user account", err)
	}

	if _, err := qtx.UpsertUserSettings(ctx, db.UpsertUserSettingsParams{
		UserID:            user.ID,
		NotifySms:         true,
		NotifyEmail:       true,
		NotifyJobMatches:  true,
		ProfileVisibility: "VERIFIED_EMPLOYERS",
		PreferredLanguage: "en",
	}); err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "SETTINGS_INIT_FAILED", "failed to initialize user settings", err)
	}

	starterPlan, err := qtx.GetSubscriptionPlanByCode(ctx, "STARTER")
	if err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "PLAN_LOOKUP_FAILED", "default STARTER subscription plan is missing", err)
	}

	now := time.Now().UTC()
	trialEnds := now.Add(30 * 24 * time.Hour)
	introEnds := now.Add(60 * 24 * time.Hour)

	if _, err := qtx.CreateUserSubscription(ctx, db.CreateUserSubscriptionParams{
		UserID:                   user.ID,
		PlanID:                   starterPlan.ID,
		BillingPhase:             "TRIAL_FREE",
		TrialEndsAt:              pgtype.Timestamptz{Time: trialEnds, Valid: true},
		IntroEndsAt:              pgtype.Timestamptz{Time: introEnds, Valid: true},
		CurrentPeriodStartsAt:    pgtype.Timestamptz{Time: now, Valid: true},
		CurrentPeriodEndsAt:      pgtype.Timestamptz{Time: trialEnds, Valid: true},
		PreferredPaymentProvider: "PAYHERE",
		AutoRenew:                true,
	}); err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "SUBSCRIPTION_INIT_FAILED", "failed to initialize trial subscription", err)
	}

	if req.PrimaryRole == "CANDIDATE" {
		var zeroExp pgtype.Numeric
		_ = zeroExp.Scan("0.0")
		if _, err := qtx.CreateCandidateProfile(ctx, db.CreateCandidateProfileParams{
			UserID:          user.ID,
			FullName:        req.FullName,
			WorkPreference:  "BOTH",
			ExtractedSkills: []byte("[]"),
			OccupationCodes: []byte("[]"),
			ExperienceYears: zeroExp,
			CvReviewStatus:  "PENDING_REVIEW",
		}); err != nil {
			return nil, httperr.Wrap(http.StatusInternalServerError, "CANDIDATE_PROFILE_INIT_FAILED", "failed to initialize candidate profile", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "TX_COMMIT_FAILED", "failed to commit registration", err)
	}

	userUUID := uuid.UUID(user.ID.Bytes)
	token, expiresIn, err := s.tokens.IssueAccessToken(userUUID, user.PrimaryRole)
	if err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "TOKEN_ISSUE_FAILED", "failed to issue access token", err)
	}

	return &AuthResponse{
		AccessToken:      token,
		TokenType:        "Bearer",
		ExpiresInSeconds: expiresIn,
		User: UserSummary{
			ID:          userUUID,
			Email:       user.Email,
			PhoneE164:   user.PhoneE164,
			PrimaryRole: user.PrimaryRole,
			IsActive:    user.IsActive,
		},
	}, nil
}

// Login authenticates a user by email or phone_e164 and returns a signed JWT.
func (s *Service) Login(ctx context.Context, req LoginRequest) (*AuthResponse, error) {
	identifier := strings.TrimSpace(req.Identifier)
	if identifier == "" {
		identifier = strings.TrimSpace(req.Email)
	}
	if identifier == "" {
		identifier = strings.TrimSpace(req.PhoneE164)
	}
	if identifier == "" || req.Password == "" {
		return nil, httperr.New(http.StatusBadRequest, "INVALID_CREDENTIALS", "email or phone_e164 and password are required")
	}
	if strings.Contains(identifier, "@") {
		identifier = strings.ToLower(identifier)
	}

	user, err := s.queries.GetUserByEmailOrPhone(ctx, identifier)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, httperr.New(http.StatusUnauthorized, "INVALID_CREDENTIALS", "invalid email/phone or password")
		}
		return nil, httperr.Wrap(http.StatusInternalServerError, "LOGIN_FAILED", "failed to look up user", err)
	}

	if !user.IsActive || user.DeletedAt.Valid {
		return nil, httperr.New(http.StatusForbidden, "USER_INACTIVE", "user account is inactive")
	}

	ok, err := VerifyPassword(req.Password, user.PasswordHash)
	if err != nil || !ok {
		return nil, httperr.New(http.StatusUnauthorized, "INVALID_CREDENTIALS", "invalid email/phone or password")
	}

	userUUID := uuid.UUID(user.ID.Bytes)
	token, expiresIn, err := s.tokens.IssueAccessToken(userUUID, user.PrimaryRole)
	if err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "TOKEN_ISSUE_FAILED", "failed to issue access token", err)
	}

	return &AuthResponse{
		AccessToken:      token,
		TokenType:        "Bearer",
		ExpiresInSeconds: expiresIn,
		User: UserSummary{
			ID:          userUUID,
			Email:       user.Email,
			PhoneE164:   user.PhoneE164,
			PrimaryRole: user.PrimaryRole,
			IsActive:    user.IsActive,
		},
	}, nil
}

// Me returns the authenticated user's profile, settings, subscription phase, and role profile status.
func (s *Service) Me(ctx context.Context, userUUID uuid.UUID) (*MeResponse, error) {
	pgUserID := pgtype.UUID{Bytes: userUUID, Valid: true}
	user, err := s.queries.GetUserByID(ctx, pgUserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, httperr.New(http.StatusNotFound, "USER_NOT_FOUND", "user not found")
		}
		return nil, httperr.Wrap(http.StatusInternalServerError, "USER_LOOKUP_FAILED", "failed to fetch user", err)
	}

	resp := &MeResponse{
		User: UserSummary{
			ID:          userUUID,
			Email:       user.Email,
			PhoneE164:   user.PhoneE164,
			PrimaryRole: user.PrimaryRole,
			IsActive:    user.IsActive,
		},
		RoleProfileStatus: map[string]string{},
	}

	if settings, err := s.queries.GetUserSettings(ctx, pgUserID); err == nil {
		resp.Settings = &SettingsSummary{
			NotifySMS:         settings.NotifySms,
			NotifyEmail:       settings.NotifyEmail,
			NotifyJobMatches:  settings.NotifyJobMatches,
			ProfileVisibility: settings.ProfileVisibility,
			PreferredLanguage: settings.PreferredLanguage,
		}
	}

	if sub, err := s.queries.GetUserSubscriptionByUserID(ctx, pgUserID); err == nil {
		remaining := int(math.Ceil(time.Until(sub.CurrentPeriodEndsAt.Time).Hours() / 24.0))
		if remaining < 0 {
			remaining = 0
		}
		subSummary := &SubSummary{
			BillingPhase:        sub.BillingPhase,
			CurrentPeriodEndsAt: sub.CurrentPeriodEndsAt.Time,
			RemainingDays:       remaining,
			AutoRenew:           sub.AutoRenew,
		}
		if sub.TrialEndsAt.Valid {
			t := sub.TrialEndsAt.Time
			subSummary.TrialEndsAt = &t
		}
		if sub.IntroEndsAt.Valid {
			t := sub.IntroEndsAt.Time
			subSummary.IntroEndsAt = &t
		}
		resp.Subscription = subSummary
	}

	switch user.PrimaryRole {
	case "CANDIDATE":
		if cp, err := s.queries.GetCandidateProfileByUserID(ctx, pgUserID); err == nil {
			resp.RoleProfileStatus["cv_review_status"] = cp.CvReviewStatus
			resp.RoleProfileStatus["candidate_profile_id"] = uuid.UUID(cp.ID.Bytes).String()
		} else {
			resp.RoleProfileStatus["cv_review_status"] = "NOT_CREATED"
		}
	case "EMPLOYER":
		if hc, err := s.queries.GetHiringCompanyByOwnerUserID(ctx, pgUserID); err == nil {
			resp.RoleProfileStatus["verification_status"] = hc.VerificationStatus
			resp.RoleProfileStatus["hiring_company_id"] = uuid.UUID(hc.ID.Bytes).String()
		} else {
			resp.RoleProfileStatus["verification_status"] = "NOT_REGISTERED"
		}
	}

	return resp, nil
}

