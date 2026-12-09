package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config holds validated runtime configuration for the Horizon Go Core API.
type Config struct {
	Port                string
	DatabaseURL         string
	JWTSecret           string
	JWTIssuer           string
	JWTAccessTTLMinutes int
	MinIOEndpoint       string
	MinIOAccessKey      string
	MinIOSecretKey      string
	MinIOUseSSL         bool
	MinIOBucketCVs      string
	MinIOBucketDocs     string
	CORSAllowOrigins    string
	AIServiceURL        string
	InternalAPIKey      string
}

// Load reads required environment variables and validates their presence and format.
func Load() (*Config, error) {
	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = strings.TrimSpace(os.Getenv("GO_PORT"))
	}
	if port == "" {
		port = "8080"
	}

	dbURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dbURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}

	jwtSecret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if jwtSecret == "" {
		return nil, fmt.Errorf("JWT_SECRET is required")
	}

	jwtIssuer := strings.TrimSpace(os.Getenv("JWT_ISSUER"))
	if jwtIssuer == "" {
		jwtIssuer = "horizon-portal"
	}

	ttlMinutes := 15
	if rawTTL := strings.TrimSpace(os.Getenv("JWT_ACCESS_TTL_MINUTES")); rawTTL != "" {
		parsed, err := strconv.Atoi(rawTTL)
		if err != nil || parsed <= 0 {
			return nil, fmt.Errorf("JWT_ACCESS_TTL_MINUTES must be a positive integer")
		}
		ttlMinutes = parsed
	}

	minioEndpoint := strings.TrimSpace(os.Getenv("MINIO_ENDPOINT"))
	if minioEndpoint == "" {
		return nil, fmt.Errorf("MINIO_ENDPOINT is required")
	}

	minioAccessKey := strings.TrimSpace(os.Getenv("MINIO_ACCESS_KEY"))
	if minioAccessKey == "" {
		minioAccessKey = strings.TrimSpace(os.Getenv("MINIO_ROOT_USER"))
	}
	if minioAccessKey == "" {
		return nil, fmt.Errorf("MINIO_ACCESS_KEY is required")
	}

	minioSecretKey := strings.TrimSpace(os.Getenv("MINIO_SECRET_KEY"))
	if minioSecretKey == "" {
		minioSecretKey = strings.TrimSpace(os.Getenv("MINIO_ROOT_PASSWORD"))
	}
	if minioSecretKey == "" {
		return nil, fmt.Errorf("MINIO_SECRET_KEY is required")
	}

	minioUseSSL := false
	if rawSSL := strings.TrimSpace(os.Getenv("MINIO_USE_SSL")); rawSSL != "" {
		parsed, err := strconv.ParseBool(rawSSL)
		if err != nil {
			return nil, fmt.Errorf("MINIO_USE_SSL must be a boolean")
		}
		minioUseSSL = parsed
	}

	bucketCVs := strings.TrimSpace(os.Getenv("MINIO_BUCKET_CVS"))
	if bucketCVs == "" {
		bucketCVs = "horizon-cvs"
	}

	bucketDocs := strings.TrimSpace(os.Getenv("MINIO_BUCKET_DOCS"))
	if bucketDocs == "" {
		bucketDocs = "horizon-docs"
	}

	corsOrigins := strings.TrimSpace(os.Getenv("CORS_ALLOW_ORIGINS"))
	if corsOrigins == "" {
		corsOrigins = "http://localhost:3000"
	}

	aiServiceURL := strings.TrimSpace(os.Getenv("AI_SERVICE_URL"))
	if aiServiceURL == "" {
		aiServiceURL = "http://localhost:8000"
	}

	internalAPIKey := strings.TrimSpace(os.Getenv("INTERNAL_API_KEY"))

	return &Config{
		Port:                port,
		DatabaseURL:         dbURL,
		JWTSecret:           jwtSecret,
		JWTIssuer:           jwtIssuer,
		JWTAccessTTLMinutes: ttlMinutes,
		MinIOEndpoint:       minioEndpoint,
		MinIOAccessKey:      minioAccessKey,
		MinIOSecretKey:      minioSecretKey,
		MinIOUseSSL:         minioUseSSL,
		MinIOBucketCVs:      bucketCVs,
		MinIOBucketDocs:     bucketDocs,
		CORSAllowOrigins:    corsOrigins,
		AIServiceURL:        aiServiceURL,
		InternalAPIKey:      internalAPIKey,
	}, nil
}

