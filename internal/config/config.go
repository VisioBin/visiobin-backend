package config

import (
	"fmt"
	"net"
	"net/url"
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

		databaseURL = buildDatabaseURL(dbUser, dbPassword, dbHost, dbPort, dbName, dbSSLMode)
	}

	// Reject well-known placeholder DB passwords (docker-compose examples
	// ship "postgres"). The password is read from the final DATABASE_URL
	// so both direct env and compose-constructed URLs are covered.
	dbPassword := os.Getenv("DB_PASSWORD")
	if parsed, err := url.Parse(databaseURL); err == nil && parsed.User != nil {
		if pw, ok := parsed.User.Password(); ok {
			dbPassword = pw
		}
	}
	if err := validateDBPassword(dbPassword); err != nil {
		return nil, err
	}

	jwtExpiry, err := strconv.Atoi(requireEnv("JWT_EXPIRY_HOURS"))
	if err != nil {
		jwtExpiry = 24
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

	if err := validateSecretValue("JWT_SECRET", conf.JWTSecret); err != nil {
		return nil, err
	}
	if err := validateSecretValue("API_KEY", conf.APIKey); err != nil {
		return nil, err
	}

	return conf, nil
}

// buildDatabaseURL builds a postgres URL with proper userinfo encoding so
// passwords containing @, /, : etc. survive parsing (the previous Sprintf
// construction mis-parsed such passwords).
func buildDatabaseURL(user, password, host, port, name, sslmode string) string {
	u := &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, password),
		Host:     net.JoinHostPort(host, port),
		Path:     "/" + name,
		RawQuery: url.Values{"sslmode": {sslmode}}.Encode(),
	}
	return u.String()
}

// validateDBPassword rejects well-known placeholder database passwords.
// An empty value means no password auth is configured (e.g. a URL without
// userinfo) and is allowed; strength beyond the denylist is the operator's
// choice.
func validateDBPassword(password string) error {
	if password == "" {
		return nil
	}
	switch strings.ToLower(password) {
	case "postgres", "password", "passwd", "changeme", "change-me", "your_password":
		return fmt.Errorf("DB_PASSWORD is a known placeholder; set a strong unique password")
	}
	if strings.Contains(strings.ToLower(password), "change_me") {
		return fmt.Errorf("DB_PASSWORD contains a placeholder marker; set a strong unique password")
	}
	return nil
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
