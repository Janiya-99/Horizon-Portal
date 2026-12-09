package aiclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Client defines internal HTTP calls from Go to the Python AI & Scraper service.
type Client interface {
	ParseCV(ctx context.Context, candidateProfileID uuid.UUID, rawCVS3Key string) error
	EnrichJob(ctx context.Context, jobListingID uuid.UUID) error
	CrawlBatch(ctx context.Context, urls []string, sourcePriority string) error
	VerifyListing(ctx context.Context, sourceURL string) (isActive bool, reason string, err error)
}

// HTTPClient implements Client over HTTP with X-Internal-API-Key authentication.
type HTTPClient struct {
	baseURL        string
	internalAPIKey string
	httpClient     *http.Client
}

// NewHTTPClient constructs an HTTPClient for ai-python.
func NewHTTPClient(baseURL, internalAPIKey string) *HTTPClient {
	return &HTTPClient{
		baseURL:        strings.TrimRight(baseURL, "/"),
		internalAPIKey: internalAPIKey,
		httpClient: &http.Client{
			Timeout: 60 * time.Second,
		},
	}
}

func (c *HTTPClient) postJSON(ctx context.Context, path string, payload any, out any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-API-Key", c.internalAPIKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("call %s: %w", path, err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("ai-python %s returned HTTP %d: %s", path, resp.StatusCode, string(body))
	}

	if out != nil && len(body) > 0 {
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("decode %s response: %w", path, err)
		}
	}
	return nil
}

func (c *HTTPClient) ParseCV(ctx context.Context, candidateProfileID uuid.UUID, rawCVS3Key string) error {
	return c.postJSON(ctx, "/internal/ai/parse-cv", map[string]any{
		"candidate_profile_id": candidateProfileID,
		"raw_cv_s3_key":        rawCVS3Key,
	}, nil)
}

func (c *HTTPClient) EnrichJob(ctx context.Context, jobListingID uuid.UUID) error {
	return c.postJSON(ctx, "/internal/ai/enrich-job", map[string]any{
		"job_listing_id": jobListingID,
	}, nil)
}

func (c *HTTPClient) CrawlBatch(ctx context.Context, urls []string, sourcePriority string) error {
	return c.postJSON(ctx, "/internal/scraper/crawl-batch", map[string]any{
		"urls":            urls,
		"source_priority": sourcePriority,
	}, nil)
}

func (c *HTTPClient) VerifyListing(ctx context.Context, sourceURL string) (bool, string, error) {
	var resp struct {
		IsActive bool   `json:"is_active"`
		Reason   string `json:"reason"`
	}
	err := c.postJSON(ctx, "/internal/scraper/verify-listing", map[string]any{
		"source_url": sourceURL,
	}, &resp)
	if err != nil {
		return false, "", err
	}
	return resp.IsActive, resp.Reason, nil
}

