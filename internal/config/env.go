package config

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

// AppConfig holds all runtime configuration for the salesflow automation.
type AppConfig struct {
	// LLM settings
	Provider   string // "google", "openai", "anthropic"
	ModelFast  string // Model for fast/cheap calls (e.g., analysis, extraction)
	ModelStrong string // Model for important calls (e.g., scoring, outreach)

	// Feature flags
	SendEmailDirectly bool
	SaveToGoogleDocs  bool

	// Lead qualification
	QualificationThreshold float64
}

// DefaultConfig returns an AppConfig with sensible defaults, overridden by env vars.
func DefaultConfig() *AppConfig {
	cfg := &AppConfig{
		Provider:               envOr("LLM_PROVIDER", "google"),
		ModelFast:              envOr("LLM_MODEL_FAST", "gemini-2.0-flash"),
		ModelStrong:            envOr("LLM_MODEL_STRONG", "gemini-2.5-pro"),
		SendEmailDirectly:      envBool("SEND_EMAIL_DIRECTLY"),
		SaveToGoogleDocs:       envBool("SAVE_TO_GOOGLE_DOCS"),
		QualificationThreshold: envFloat("QUALIFICATION_THRESHOLD", 7.0),
	}
	return cfg
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envBool(key string) bool {
	v := strings.ToLower(os.Getenv(key))
	return v == "true" || v == "1" || v == "yes"
}

func envFloat(key string, fallback float64) float64 {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return fallback
	}
	return f
}

// LoadEnv loads key-value pairs from a .env file into the process environment
// without overriding variables that are already set.
func LoadEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
	return scanner.Err()
}
