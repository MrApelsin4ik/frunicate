package auth_test

import (
	"errors"
	"path/filepath"
	"testing"

	"p2pcalls/server/internal/auth"
	"p2pcalls/server/internal/db"
)

func TestEmailVerificationLimits(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "verification.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := auth.NewService(database)
	if err := service.SeedAdmin("verification_admin", "testing-password", "Test"); err != nil {
		t.Fatal(err)
	}
	user, err := service.GetUserByUsername("verification_admin")
	if err != nil || user == nil {
		t.Fatalf("load fixture account: %v", err)
	}
	const purpose = "link_email"
	const target = "test@example.invalid"
	issue := func() string {
		t.Helper()
		code, err := service.CreateVerificationCode(user.ID, purpose, target)
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	check := func(code string, want bool) {
		t.Helper()
		ok, got, err := service.ConsumeVerificationCode(user.ID, purpose, code)
		if err != nil || ok != want || (ok && got != target) {
			t.Fatalf("verification returned %t, target %q, error %v", ok, got, err)
		}
	}
	code := issue()
	for range 5 {
		check("xxxxxx", false)
	}
	check(code, false)
	next := issue()
	check(next, true)
	check(next, false)
	issue()
	issue()
	if _, err := service.CreateVerificationCode(user.ID, purpose, target); !errors.Is(err, auth.ErrVerificationRateLimited) {
		t.Fatalf("issuance limit returned %v", err)
	}
}
