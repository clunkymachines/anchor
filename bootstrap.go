package main

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"os"

	"anchor/internal/db"
	"anchor/internal/domain"

	"golang.org/x/crypto/bcrypt"
)

// ensureBootstrapData creates the admin user needed for first startup.
func ensureBootstrapData(ctx context.Context, store *db.Store) error {
	count, err := store.UserCount(ctx)
	if err != nil {
		return err
	}
	email := envOrDefault("ANCHOR_ADMIN_EMAIL", "admin@anchor.local")
	if count > 0 {
		return recoverBootstrapAdmin(ctx, store, email)
	}

	name := envOrDefault("ANCHOR_ADMIN_NAME", "Anchor Admin")
	password := os.Getenv("ANCHOR_ADMIN_PASSWORD")
	generated := password == ""
	if generated {
		password = rand.Text()
	}

	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	_, err = store.CreateUser(ctx, domain.User{
		Email:        email,
		Name:         name,
		PasswordHash: string(passwordHash),
		IsAdmin:      true,
	})
	if err != nil {
		return err
	}

	if generated {
		// This is the only place where the password can be read.
		slog.Warn("created bootstrap admin user with a generated password; sign in and change it", "email", email, "password", password)
		return nil
	}
	slog.Info("created bootstrap admin user", "email", email)
	return nil
}

// recoverBootstrapAdmin grants admin rights to email only when the instance has
// no administrator left. Otherwise anyone who takes over that address would be
// promoted at the next restart.
func recoverBootstrapAdmin(ctx context.Context, store *db.Store, email string) error {
	adminCount, err := store.AdminCount(ctx)
	if err != nil {
		return err
	}
	if adminCount > 0 {
		return nil
	}
	user, err := store.FindUserByEmail(ctx, email)
	if errors.Is(err, db.ErrNotFound) {
		slog.Warn("no Anchor administrator exists; set ANCHOR_ADMIN_EMAIL to an existing account and restart", "email", email)
		return nil
	}
	if err != nil {
		return err
	}
	if err := store.SetUserAdmin(ctx, user.ID, true); err != nil {
		return err
	}
	slog.Info("granted bootstrap admin access", "email", email)
	return nil
}
