package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	Port           string
	Env            string
	DatabaseURL    string
	JWTSecret      string
	JWTExpiryHours int
	FCMServerKey   string
	APIKey         string
	AllowedOrigins []string
}

func Load() (*Config, error) {
	// Repo-local .env first, then the shared one from a sibling visiobin-infra clone.
	_ = godotenv.Load(".env")
	_ = godotenv.Load("../visiobin-infra/.env")

	port := requireEnv("PORT")
	env := getEnv("ENV", "development")

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		dbHost := requireEnv("DB_HOST")
		dbPort := requireEnv("DB_PORT")
		dbUser := requireEnv("DB_USER")
		dbPassword := requireEnv("DB_PASSWORD")
		dbName := requireEnv("DB_NAME")
		dbSSLMode := requireEnv("DB_SSLMODE")

		databaseURL = fmt.Sprintf(
			"postgres://%s:%s@%s:%s/%s?sslmode=%s",
			dbUser, dbPassword, dbHost, dbPort, dbName, dbSSLMode,
		)
	}

	jwtExpiry, err := strconv.Atoi(requireEnv("JWT_EXPIRY_HOURS"))
	if err != nil {
		jwtExpiry = 72
	}

	conf := &Config{
		Port:           port,
		Env:            env,
		DatabaseURL:    databaseURL,
		JWTSecret:      requireEnv("JWT_SECRET"),
		JWTExpiryHours: jwtExpiry,
		FCMServerKey:   getEnv("FCM_SERVER_KEY", ""),
		APIKey:         requireEnv("API_KEY"),
		AllowedOrigins: splitEnvList(requireEnv("ALLOWED_ORIGINS")),
	}

	// shortcut: DB_PASSWORD placeholder (e.g. "postgres" from compose examples)
	// is not rejected here; upgrade when the deployment stops using example defaults.
	if err := validateSecretValue("JWT_SECRET", conf.JWTSecret); err != nil {
		return nil, err
	}
	if err := validateSecretValue("API_KEY", conf.APIKey); err != nil {
		return nil, err
	}

	return conf, nil
}

// validateSecretValue rejects empty, known-placeholder, and short secrets so
// copying .env.example unchanged cannot boot a forgeable deployment.
func validateSecretValue(name, value string) error {
	if value == "" {
		return fmt.Errorf("%s is required", name)
	}
	switch value {
	case "your_super_secret_key_change_me", "your_iot_api_key_change_me":
		return fmt.Errorf("%s is set to a known placeholder from .env.example; set a strong secret", name)
	}
	if strings.Contains(value, "change_me") {
		return fmt.Errorf("%s contains a placeholder marker; set a strong secret", name)
	}
	if len(value) < 16 {
		return fmt.Errorf("%s is too short (minimum 16 characters)", name)
	}
	return nil
}

func requireEnv(key string) string {
	value := os.Getenv(key)
	if value == "" {
		panic(fmt.Sprintf("missing required environment variable: %s", key))
	}
	return value
}

func splitEnvList(value string) []string {
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func getEnv(key, fallback string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
	}
	return fallback
}
