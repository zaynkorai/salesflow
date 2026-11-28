package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadEnv(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	content := "# comment\nFOO_TEST_KEY=\"bar_val\"\nBAR_TEST_KEY='baz_val'\n"
	if err := os.WriteFile(envPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Unsetenv("FOO_TEST_KEY")
		_ = os.Unsetenv("BAR_TEST_KEY")
	})

	if err := LoadEnv(envPath); err != nil {
		t.Fatalf("LoadEnv failed: %v", err)
	}
	if got := os.Getenv("FOO_TEST_KEY"); got != "bar_val" {
		t.Fatalf("expected bar_val, got %q", got)
	}
	if got := os.Getenv("BAR_TEST_KEY"); got != "baz_val" {
		t.Fatalf("expected baz_val, got %q", got)
	}
}
