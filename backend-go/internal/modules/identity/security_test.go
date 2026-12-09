package identity

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestHashAndVerifyPassword(t *testing.T) {
	hash, err := HashPassword("StrongPass#2026")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}

	ok, err := VerifyPassword("StrongPass#2026", hash)
	if err != nil {
		t.Fatalf("VerifyPassword returned error: %v", err)
	}
	if !ok {
		t.Fatal("expected password verification to succeed")
	}

	okWrong, err := VerifyPassword("WrongPass#2026", hash)
	if err != nil {
		t.Fatalf("VerifyPassword returned error on wrong password: %v", err)
	}
	if okWrong {
		t.Fatal("expected wrong password to fail verification")
	}
}

func TestTokenManager(t *testing.T) {
	tm := NewTokenManager("test-secret-key-at-least-32-chars", "horizon-portal", 15*time.Minute)
	uid := uuid.New()

	token, ttl, err := tm.IssueAccessToken(uid, "EMPLOYER")
	if err != nil {
		t.Fatalf("IssueAccessToken failed: %v", err)
	}
	if ttl != 900 {
		t.Fatalf("expected ttl 900, got %d", ttl)
	}

	claims, err := tm.ParseAccessToken(token)
	if err != nil {
		t.Fatalf("ParseAccessToken failed: %v", err)
	}
	if claims.UserID != uid.String() || claims.PrimaryRole != "EMPLOYER" {
		t.Fatalf("unexpected claims: %+v", claims)
	}

	if _, err := tm.ParseAccessToken(token + "tampered"); err == nil {
		t.Fatal("expected tampered token to fail validation")
	}
}

