package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCloudCredential(t *testing.T) {
	dir := t.TempDir()
	const fallback = "TEST_TOKENNORI_CREDENTIAL"
	t.Setenv(fallback, "fixture environment")
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	if got := cloudCredential("writer", fallback); got != "fixture environment" {
		t.Fatal("expected environment credential without systemd")
	}
	t.Setenv("CREDENTIALS_DIRECTORY", dir)
	if got := cloudCredential("writer", fallback); got != "" {
		t.Fatal("must not fall back when systemd credential is missing")
	}
	if err := os.WriteFile(filepath.Join(dir, "writer"), []byte("fixture systemd\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := cloudCredential("writer", fallback); got != "fixture systemd" {
		t.Fatal("expected trimmed systemd credential")
	}
}
