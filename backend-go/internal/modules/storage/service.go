// Package storage manages private S3/MinIO object storage and short-lived pre-signed URLs.
package storage

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/config"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
)

const (
	MaxUploadBytes       int64 = 5 * 1024 * 1024 // 5 MB
	PresignExpirySeconds       = 900
	PresignExpiry              = 15 * time.Minute

	PurposeCandidateCV        = "CANDIDATE_CV"
	PurposeEmployerBR         = "EMPLOYER_BR"
	PurposeAgentQualification = "AGENT_QUALIFICATION"
)

var (
	sha256HexRegex    = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	unsafeFileCharReg = regexp.MustCompile(`[^a-zA-Z0-9._-]`)
)

// Client defines the storage operations exposed across modular monolith boundaries.
type Client interface {
	PresignUpload(ctx context.Context, userID uuid.UUID, req PresignUploadRequest) (*PresignUploadResponse, error)
	PresignDownload(ctx context.Context, bucket, s3Key string, expiry time.Duration) (string, error)
	CheckBuckets(ctx context.Context, buckets ...string) error
	BucketCVs() string
	BucketDocs() string
}

// PresignUploadRequest is the payload for requesting a 15-minute private upload URL.
type PresignUploadRequest struct {
	Purpose        string `json:"purpose"`
	FileName       string `json:"file_name"`
	ContentType    string `json:"content_type"`
	FileSizeBytes  int64  `json:"file_size_bytes"`
	SHA256Checksum string `json:"sha256_checksum"`
}

// PresignUploadResponse returns the pre-signed PUT URL and private object key metadata.
type PresignUploadResponse struct {
	UploadURL        string `json:"upload_url"`
	Bucket           string `json:"bucket"`
	S3Key            string `json:"s3_key"`
	ExpiresInSeconds int    `json:"expires_in_seconds"`
}

// Service implements Client backed by MinIO/S3.
type Service struct {
	s3Client      *s3.Client
	presignClient *s3.PresignClient
	bucketCVs     string
	bucketDocs    string
}

// NewS3Client initializes an AWS SDK v2 S3 client configured for MinIO path-style access.
func NewS3Client(ctx context.Context, cfg *config.Config) (*s3.Client, error) {
	scheme := "http"
	if cfg.MinIOUseSSL {
		scheme = "https"
	}
	endpoint := strings.TrimPrefix(strings.TrimPrefix(cfg.MinIOEndpoint, "http://"), "https://")
	baseEndpoint := fmt.Sprintf("%s://%s", scheme, endpoint)

	awsCfg, err := awsconfig.LoadDefaultConfig(
		ctx,
		awsconfig.WithRegion("us-east-1"),
		awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(cfg.MinIOAccessKey, cfg.MinIOSecretKey, ""),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("load aws config: %w", err)
	}

	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(baseEndpoint)
		o.UsePathStyle = true
	})

	return client, nil
}

// NewService constructs a storage Service.
func NewService(s3Client *s3.Client, bucketCVs, bucketDocs string) *Service {
	var presigner *s3.PresignClient
	if s3Client != nil {
		presigner = s3.NewPresignClient(s3Client)
	}
	return &Service{
		s3Client:      s3Client,
		presignClient: presigner,
		bucketCVs:     bucketCVs,
		bucketDocs:    bucketDocs,
	}
}

func (s *Service) BucketCVs() string  { return s.bucketCVs }
func (s *Service) BucketDocs() string { return s.bucketDocs }

// PresignUpload validates upload metadata and issues a 15-minute pre-signed PUT URL.
func (s *Service) PresignUpload(ctx context.Context, userID uuid.UUID, req PresignUploadRequest) (*PresignUploadResponse, error) {
	if err := ValidateUploadRequest(req); err != nil {
		return nil, err
	}

	bucket, keyPrefix, err := s.routeDestination(req.Purpose)
	if err != nil {
		return nil, err
	}

	sanitized := SanitizeFilename(req.FileName)
	s3Key := fmt.Sprintf("%s/%s/%s_%s", keyPrefix, userID.String(), uuid.NewString(), sanitized)

	if s.presignClient == nil {
		return nil, httperr.New(http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "object storage client is not initialized")
	}

	presigned, err := s.presignClient.PresignPutObject(
		ctx,
		&s3.PutObjectInput{
			Bucket:      aws.String(bucket),
			Key:         aws.String(s3Key),
			ContentType: aws.String(req.ContentType),
		},
		s3.WithPresignExpires(PresignExpiry),
	)
	if err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "PRESIGN_FAILED", "failed to generate upload url", err)
	}

	return &PresignUploadResponse{
		UploadURL:        presigned.URL,
		Bucket:           bucket,
		S3Key:            s3Key,
		ExpiresInSeconds: PresignExpirySeconds,
	}, nil
}

// PresignDownload generates a short-lived pre-signed GET URL for an authorized caller.
func (s *Service) PresignDownload(ctx context.Context, bucket, s3Key string, expiry time.Duration) (string, error) {
	if strings.TrimSpace(bucket) == "" || strings.TrimSpace(s3Key) == "" {
		return "", httperr.New(http.StatusBadRequest, "INVALID_STORAGE_KEY", "bucket and s3_key are required")
	}
	if s.presignClient == nil {
		return "", httperr.New(http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "object storage client is not initialized")
	}

	presigned, err := s.presignClient.PresignGetObject(
		ctx,
		&s3.GetObjectInput{
			Bucket: aws.String(bucket),
			Key:    aws.String(s3Key),
		},
		s3.WithPresignExpires(expiry),
	)
	if err != nil {
		return "", httperr.Wrap(http.StatusInternalServerError, "PRESIGN_DOWNLOAD_FAILED", "failed to generate download url", err)
	}
	return presigned.URL, nil
}

// CheckBuckets verifies connectivity to all configured private buckets.
func (s *Service) CheckBuckets(ctx context.Context, buckets ...string) error {
	if s.s3Client == nil {
		return fmt.Errorf("s3 client is nil")
	}
	for _, b := range buckets {
		if _, err := s.s3Client.HeadBucket(ctx, &s3.HeadBucketInput{
			Bucket: aws.String(b),
		}); err != nil {
			return fmt.Errorf("head bucket %s: %w", b, err)
		}
	}
	return nil
}

// ValidateUploadRequest enforces size, MIME type, purpose, and SHA-256 format constraints.
func ValidateUploadRequest(req PresignUploadRequest) error {
	switch req.Purpose {
	case PurposeCandidateCV, PurposeEmployerBR, PurposeAgentQualification:
	default:
		return httperr.New(http.StatusBadRequest, "INVALID_PURPOSE", "purpose must be CANDIDATE_CV, EMPLOYER_BR, or AGENT_QUALIFICATION")
	}

	if strings.TrimSpace(req.FileName) == "" {
		return httperr.New(http.StatusBadRequest, "INVALID_FILE_NAME", "file_name is required")
	}

	if req.FileSizeBytes <= 0 || req.FileSizeBytes > MaxUploadBytes {
		return httperr.New(http.StatusBadRequest, "INVALID_FILE_SIZE", "file_size_bytes must be between 1 byte and 5 MB (5242880 bytes)")
	}

	switch req.ContentType {
	case "application/pdf", "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
	default:
		return httperr.New(http.StatusBadRequest, "UNSUPPORTED_CONTENT_TYPE", "content_type must be application/pdf or application/vnd.openxmlformats-officedocument.wordprocessingml.document")
	}

	if !sha256HexRegex.MatchString(req.SHA256Checksum) {
		return httperr.New(http.StatusBadRequest, "INVALID_CHECKSUM", "sha256_checksum must be a 64-character hex string")
	}

	return nil
}

func (s *Service) routeDestination(purpose string) (bucket, prefix string, err error) {
	switch purpose {
	case PurposeCandidateCV:
		return s.bucketCVs, "raw", nil
	case PurposeEmployerBR:
		return s.bucketDocs, "br", nil
	case PurposeAgentQualification:
		return s.bucketDocs, "qualifications", nil
	default:
		return "", "", httperr.New(http.StatusBadRequest, "INVALID_PURPOSE", "unsupported upload purpose")
	}
}

// SanitizeFilename removes directory paths and unsafe characters from user-supplied filenames.
func SanitizeFilename(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "." || base == "/" || base == "" {
		return "document"
	}
	cleaned := unsafeFileCharReg.ReplaceAllString(base, "_")
	cleaned = strings.Trim(cleaned, "._")
	if cleaned == "" {
		return "document"
	}
	if len(cleaned) > 120 {
		cleaned = cleaned[len(cleaned)-120:]
	}
	return cleaned
}

