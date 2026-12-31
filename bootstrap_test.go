package main

import (
	"context"
	"path/filepath"
	"testing"

	"anchor/internal/db"
	"anchor/internal/domain"
)

func openBootstrapStore(t *testing.T) *db.Store {
	t.Helper()
	store, err := db.Open(context.Background(), db.Config{Dialect: db.DialectSQLite, DSN: filepath.Join(t.TempDir(), "anchor.db")})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func createBootstrapUser(t *testing.T, store *db.Store, email string, isAdmin bool) int64 {
	t.Helper()
	id, err := store.CreateUser(context.Background(), domain.User{Email: email, Name: email, PasswordHash: "hash", IsAdmin: isAdmin})
	if err != nil {
		t.Fatalf("create user %s: %v", email, err)
	}
	return id
}

func bootstrapUserIsAdmin(t *testing.T, store *db.Store, email string) bool {
	t.Helper()
	user, err := store.FindUserByEmail(context.Background(), email)
	if err != nil {
		t.Fatalf("find user %s: %v", email, err)
	}
	return user.IsAdmin
}

func TestBootstrapDoesNotPromoteMemberWhoTakesTheAdminEmail(t *testing.T) {
	t.Setenv("ANCHOR_ADMIN_EMAIL", "admin@example.com")
	ctx := context.Background()
	store := openBootstrapStore(t)

	adminID := createBootstrapUser(t, store, "admin@example.com", true)
	memberID := createBootstrapUser(t, store, "member@example.com", false)
	if err := store.UpdateUserProfile(ctx, adminID, "Admin", "new-admin@example.com"); err != nil {
		t.Fatalf("rename admin: %v", err)
	}
	if err := store.UpdateUserProfile(ctx, memberID, "Member", "admin@example.com"); err != nil {
		t.Fatalf("rename member: %v", err)
	}

	if err := ensureBootstrapData(ctx, store); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if bootstrapUserIsAdmin(t, store, "admin@example.com") {
		t.Fatal("restart promoted a member who took the freed admin email")
	}
	if !bootstrapUserIsAdmin(t, store, "new-admin@example.com") {
		t.Fatal("the original admin lost their rights")
	}
}

func TestBootstrapRecoversAnInstanceWithoutAdmin(t *testing.T) {
	t.Setenv("ANCHOR_ADMIN_EMAIL", "member@example.com")
	ctx := context.Background()
	store := openBootstrapStore(t)
	createBootstrapUser(t, store, "member@example.com", false)
	createBootstrapUser(t, store, "other@example.com", false)

	if err := ensureBootstrapData(ctx, store); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if !bootstrapUserIsAdmin(t, store, "member@example.com") || bootstrapUserIsAdmin(t, store, "other@example.com") {
		t.Fatal("expected only ANCHOR_ADMIN_EMAIL to recover admin rights")
	}
}
