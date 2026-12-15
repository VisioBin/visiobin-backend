package database

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"os"

	"golang.org/x/crypto/bcrypt"
)

// generateBootstrapPassword returns a random 48-hex-char password used
// only when no admin exists and ADMIN_BOOTSTRAP_PASSWORD is not set.
func generateBootstrapPassword() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand failure is a broken OS entropy source; there is no
		// safe fallback password to use instead.
		panic(fmt.Sprintf("generate bootstrap password: %v", err))
	}
	return hex.EncodeToString(b)
}

// EnsureBootstrapAdmin creates the first admin account when none exists.
// Password source, in order: ADMIN_BOOTSTRAP_PASSWORD env, otherwise a
// generated password logged once (the operator reads it from the first
// startup logs). No-op when any admin already exists, so existing
// deployments keep their current admin untouched. This replaces the old
// static seed admin (Admin123) in migration 001.
func (db *DB) EnsureBootstrapAdmin(ctx context.Context) error {
	var admins int
	if err := db.Pool.QueryRow(ctx, "SELECT COUNT(*) FROM users WHERE role = 'admin'").Scan(&admins); err != nil {
		return fmt.Errorf("count admins: %w", err)
	}
	if admins > 0 {
		return nil
	}

	password := os.Getenv("ADMIN_BOOTSTRAP_PASSWORD")
	generated := password == ""
	if generated {
		password = generateBootstrapPassword()
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash bootstrap password: %w", err)
	}

	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO users (username, email, password_hash, full_name, role)
		VALUES ('admin', 'admin@visiobin.local', $1, 'Administrator', 'admin')
		ON CONFLICT (username) DO NOTHING`, string(hash)); err != nil {
		return fmt.Errorf("create bootstrap admin: %w", err)
	}

	if generated {
		log.Printf("⚠️ Bootstrap admin dibuat dengan password acak berikut (simpan sekarang, tidak ditampilkan lagi): %s", password)
	} else {
		log.Println("✅ Bootstrap admin dibuat dari ADMIN_BOOTSTRAP_PASSWORD")
	}
	return nil
}
