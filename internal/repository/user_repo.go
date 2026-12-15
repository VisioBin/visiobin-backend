package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/ifauze/visiobin/internal/models"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type UserRepository struct {
	pool *pgxpool.Pool
}

func NewUserRepository(pool *pgxpool.Pool) *UserRepository {
	return &UserRepository{pool: pool}
}

func (r *UserRepository) GetByUsername(ctx context.Context, username string) (*models.User, error) {
	query := `
		SELECT id, username, email, password_hash, full_name, role, fcm_token, created_at, updated_at
		FROM users 
		WHERE username = $1
	`

	var u models.User
	err := r.pool.QueryRow(ctx, query, username).Scan(
		&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.FullName,
		&u.Role, &u.FCMToken, &u.CreatedAt, &u.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("user not found: %w", err)
	}

	return &u, nil
}

func (r *UserRepository) GetByID(ctx context.Context, id string) (*models.User, error) {
	query := `
		SELECT id, username, email, password_hash, full_name, role, fcm_token, created_at, updated_at
		FROM users 
		WHERE id = $1
	`

	var u models.User
	err := r.pool.QueryRow(ctx, query, id).Scan(
		&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.FullName,
		&u.Role, &u.FCMToken, &u.CreatedAt, &u.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("user not found: %w", err)
	}

	return &u, nil
}

func (r *UserRepository) Create(ctx context.Context, username, email, passwordHash, fullName, role string) (*models.User, error) {
	if role == "" {
		role = "operator"
	}

	query := `
		INSERT INTO users (username, email, password_hash, full_name, role)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, username, email, password_hash, full_name, role, fcm_token, created_at, updated_at
	`

	var u models.User
	err := r.pool.QueryRow(ctx, query, username, email, passwordHash, fullName, role).Scan(
		&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.FullName,
		&u.Role, &u.FCMToken, &u.CreatedAt, &u.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("create user: %w", err)
	}

	return &u, nil
}

func (r *UserRepository) UpdateFCMToken(ctx context.Context, userID, token string) error {
	query := "UPDATE users SET fcm_token = $1, updated_at = NOW() WHERE id = $2"
	if _, err := r.pool.Exec(ctx, query, token, userID); err != nil {
		return fmt.Errorf("update fcm token: %w", err)
	}
	return nil
}

func (r *UserRepository) UpdateProfile(ctx context.Context, userID, fullName, email, passwordHash string) error {
	var query string
	var err error
	if passwordHash != "" {
		query = "UPDATE users SET full_name = $1, email = $2, password_hash = $3, updated_at = NOW() WHERE id = $4"
		_, err = r.pool.Exec(ctx, query, fullName, email, passwordHash, userID)
	} else {
		query = "UPDATE users SET full_name = $1, email = $2, updated_at = NOW() WHERE id = $3"
		_, err = r.pool.Exec(ctx, query, fullName, email, userID)
	}

	if err != nil {
		return fmt.Errorf("update profile: %w", err)
	}
	return nil
}

func (r *UserRepository) GetOperators(ctx context.Context) ([]models.User, error) {
	query := `
		SELECT id, username, email, password_hash, full_name, role, fcm_token, created_at, updated_at
		FROM users 
	`

	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []models.User
	for rows.Next() {
		var u models.User
		err := rows.Scan(
			&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.FullName,
			&u.Role, &u.FCMToken, &u.CreatedAt, &u.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		users = append(users, u)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list users rows: %w", err)
	}

	return users, nil
}

// RegisterFCMToken upserts a device token for a user. A token belongs to
// exactly one user at a time: re-registering it from another account moves
// it (device handed over / reinstalled app).
func (r *UserRepository) RegisterFCMToken(ctx context.Context, userID, token string) error {
	query := `
		INSERT INTO fcm_tokens (token, user_id)
		VALUES ($1, $2)
		ON CONFLICT (token) DO UPDATE SET user_id = EXCLUDED.user_id, updated_at = NOW()
	`
	if _, err := r.pool.Exec(ctx, query, token, userID); err != nil {
		return fmt.Errorf("register fcm token: %w", err)
	}
	return nil
}

// GetFCMTokensByUser returns every registered device token for a user.
func (r *UserRepository) GetFCMTokensByUser(ctx context.Context, userID string) ([]string, error) {
	rows, err := r.pool.Query(ctx, "SELECT token FROM fcm_tokens WHERE user_id = $1 ORDER BY updated_at DESC", userID)
	if err != nil {
		return nil, fmt.Errorf("get user fcm tokens: %w", err)
	}
	defer rows.Close()

	var tokens []string
	for rows.Next() {
		var token string
		if err := rows.Scan(&token); err != nil {
			return nil, fmt.Errorf("scan user fcm token: %w", err)
		}
		tokens = append(tokens, token)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("user fcm tokens rows: %w", err)
	}
	return tokens, nil
}

// DeleteFCMToken removes a stale token (unregistered at FCM).
func (r *UserRepository) DeleteFCMToken(ctx context.Context, token string) error {
	if _, err := r.pool.Exec(ctx, "DELETE FROM fcm_tokens WHERE token = $1", token); err != nil {
		return fmt.Errorf("delete fcm token: %w", err)
	}
	return nil
}

// GetAllFCMTokens mengembalikan semua FCM token dari operator dan admin yang terdaftar.
// Digunakan oleh NotificationService untuk broadcast alert ke semua petugas.
func (r *UserRepository) GetAllFCMTokens(ctx context.Context) ([]string, error) {
	query := `
		SELECT t.token
		FROM fcm_tokens t
		JOIN users u ON u.id = t.user_id
		WHERE u.role IN ('operator', 'admin', 'technician')
	`

	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("get fcm tokens: %w", err)
	}
	defer rows.Close()

	var tokens []string
	for rows.Next() {
		var token string
		if err := rows.Scan(&token); err != nil {
			continue
		}
		tokens = append(tokens, token)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("fcm tokens rows: %w", err)
	}

	return tokens, nil
}

func (r *UserRepository) GetFCMToken(ctx context.Context, userID string) (string, error) {
	// Authoritative per-device table first.
	var token string
	err := r.pool.QueryRow(ctx, "SELECT token FROM fcm_tokens WHERE user_id = $1 ORDER BY updated_at DESC LIMIT 1", userID).Scan(&token)
	if err == nil {
		return token, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	// Fallback: legacy single-token column (not yet backfilled).
	var legacy string
	if err := r.pool.QueryRow(ctx, "SELECT COALESCE(fcm_token, '') FROM users WHERE id = $1", userID).Scan(&legacy); err != nil {
		return "", err
	}
	return legacy, nil
}

func (r *UserRepository) Delete(ctx context.Context, id string) error {
	query := "DELETE FROM users WHERE id = $1"
	tag, err := r.pool.Exec(ctx, query, id)
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: delete user %s", ErrNotFound, id)
	}
	return nil
}

func (r *UserRepository) UpdateRole(ctx context.Context, userID, role string) error {
	query := "UPDATE users SET role = $1, updated_at = NOW() WHERE id = $2"
	tag, err := r.pool.Exec(ctx, query, role, userID)
	if err != nil {
		return fmt.Errorf("update role: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: update role for user %s", ErrNotFound, userID)
	}
	return nil
}

