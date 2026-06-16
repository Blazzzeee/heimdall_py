// Package config provides small environment-variable helpers and dotenv
// loading shared by all Heimdall components. Each binary builds its own typed
// configuration from these helpers.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

// LoadDotenv loads a .env file from the current working directory if present.
// A missing file is not an error (mirrors python-dotenv's load_dotenv()).
func LoadDotenv() {
	_ = godotenv.Load()
}

// String returns the env value for key, or def if unset/empty.
func String(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// Int returns the env value for key parsed as an int, or def on miss/parse error.
func Int(key string, def int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// Float returns the env value for key parsed as a float64, or def on miss/parse error.
func Float(key string, def float64) float64 {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}

// Bool reports whether key is set to a truthy value (1/true/yes, case-insensitive).
func Bool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

// Require returns the env value for key, or an error if it is unset/empty.
func Require(key string) (string, error) {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v, nil
	}
	return "", fmt.Errorf("%s must be set", key)
}
