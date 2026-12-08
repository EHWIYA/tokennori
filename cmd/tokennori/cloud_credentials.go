package main

import (
	"os"
	"path/filepath"
	"strings"
)

// Prefer systemd credentials so the service does not expose secrets in its environment.
func cloudCredential(name, fallback string) string {
	if dir := os.Getenv("CREDENTIALS_DIRECTORY"); dir != "" {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b))
	}
	return os.Getenv(fallback)
}
