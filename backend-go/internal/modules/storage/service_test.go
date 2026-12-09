package storage

import (
	"strings"
	"testing"
)

func TestValidateUploadRequest(t *testing.T) {
	validSHA := strings.Repeat("a", 64)

	cases := []struct {
		name    string
		req     PresignUploadRequest
		wantErr bool
	}{
		{
			name: "valid candidate pdf",
			req: PresignUploadRequest{
				Purpose:        PurposeCandidateCV,
				FileName:       "my_cv.pdf",
				ContentType:    "application/pdf",
				FileSizeBytes:  1024 * 500,
				SHA256Checksum: validSHA,
			},
			wantErr: false,
		},
		{
			name: "valid employer docx",
			req: PresignUploadRequest{
				Purpose:        PurposeEmployerBR,
				FileName:       "br_cert.docx",
				ContentType:    "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
				FileSizeBytes:  MaxUploadBytes,
				SHA256Checksum: validSHA,
			},
			wantErr: false,
		},
		{
			name: "exceeds 5mb",
			req: PresignUploadRequest{
				Purpose:        PurposeCandidateCV,
				FileName:       "big.pdf",
				ContentType:    "application/pdf",
				FileSizeBytes:  MaxUploadBytes + 1,
				SHA256Checksum: validSHA,
			},
			wantErr: true,
		},
		{
			name: "zero size",
			req: PresignUploadRequest{
				Purpose:        PurposeCandidateCV,
				FileName:       "empty.pdf",
				ContentType:    "application/pdf",
				FileSizeBytes:  0,
				SHA256Checksum: validSHA,
			},
			wantErr: true,
		},
		{
			name: "unsupported mime type",
			req: PresignUploadRequest{
				Purpose:        PurposeCandidateCV,
				FileName:       "avatar.png",
				ContentType:    "image/png",
				FileSizeBytes:  1000,
				SHA256Checksum: validSHA,
			},
			wantErr: true,
		},
		{
			name: "invalid purpose",
			req: PresignUploadRequest{
				Purpose:        "PUBLIC_AVATAR",
				FileName:       "cv.pdf",
				ContentType:    "application/pdf",
				FileSizeBytes:  1000,
				SHA256Checksum: validSHA,
			},
			wantErr: true,
		},
		{
			name: "invalid sha256",
			req: PresignUploadRequest{
				Purpose:        PurposeCandidateCV,
				FileName:       "cv.pdf",
				ContentType:    "application/pdf",
				FileSizeBytes:  1000,
				SHA256Checksum: "not-a-sha256",
			},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateUploadRequest(tc.req)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateUploadRequest() err = %v, wantErr = %v", err, tc.wantErr)
			}
		})
	}
}

func TestSanitizeFilename(t *testing.T) {
	got := SanitizeFilename("../../etc/my resume (final)!.pdf")
	if strings.Contains(got, "/") || strings.Contains(got, "..") {
		t.Fatalf("expected path traversal removed, got %q", got)
	}
	if !strings.HasSuffix(got, ".pdf") {
		t.Fatalf("expected .pdf suffix preserved, got %q", got)
	}
}

