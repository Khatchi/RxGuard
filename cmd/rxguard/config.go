package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const defaultBaseURL = "http://localhost:8080"

// cliConfig stores user default connection settings in ~/.config/rxguard/config.json.
type cliConfig struct {
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key,omitempty"`
}

func defaultConfigPath() (string, error) {
	if custom := strings.TrimSpace(os.Getenv("RXGUARD_CONFIG")); custom != "" {
		return filepath.Clean(custom), nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate user config dir: %w", err)
	}
	return filepath.Join(dir, "rxguard", "config.json"), nil
}

func loadConfig(path string) (cliConfig, error) {
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cliConfig{BaseURL: defaultBaseURL}, nil
		}
		return cliConfig{}, fmt.Errorf("read config %s: %w", path, err)
	}
	var cfg cliConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cliConfig{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		cfg.BaseURL = defaultBaseURL
	}
	return cfg, nil
}

func saveConfig(path string, cfg cliConfig) error {
	if err := os.MkdirAll(filepath.Dir(filepath.Clean(path)), 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	// #nosec G117 -- intentional persistence of user CLI credentials in 0600 owner-only config file
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(filepath.Clean(path), raw, 0o600); err != nil {
		return fmt.Errorf("write config %s: %w", path, err)
	}
	return nil
}

// resolveConnection resolves base URL and API key with precedence: flags -> env vars -> saved config -> default.
func resolveConnection(flagURL, flagKey string) (string, string) {
	cfgPath, err := defaultConfigPath()
	var cfg cliConfig
	if err == nil {
		cfg, _ = loadConfig(cfgPath)
	}

	baseURL := cfg.BaseURL
	if envURL := strings.TrimSpace(os.Getenv("RXGUARD_BASE_URL")); envURL != "" {
		baseURL = envURL
	}
	if f := strings.TrimSpace(flagURL); f != "" {
		baseURL = f
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = defaultBaseURL
	}

	apiKey := cfg.APIKey
	if envKey := strings.TrimSpace(os.Getenv("RXGUARD_API_KEY")); envKey != "" {
		apiKey = envKey
	}
	if f := strings.TrimSpace(flagKey); f != "" {
		apiKey = f
	}

	return baseURL, apiKey
}

// maskKey hides the secret portion of an RxGuard API key while keeping its prefix visible for debugging.
func maskKey(key string) string {
	k := strings.TrimSpace(key)
	if k == "" {
		return "(not set)"
	}
	parts := strings.Split(k, "_")
	if len(parts) == 4 && parts[0] == "rxg" {
		return fmt.Sprintf("%s_%s_%s_****", parts[0], parts[1], parts[2])
	}
	if len(k) <= 6 {
		return "****"
	}
	return k[:4] + "****"
}
