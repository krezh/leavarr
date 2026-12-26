package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadSecretFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	ref := SecretRef{File: path}
	if _, err := ref.Read(); err == nil {
		t.Error("a missing file gave no error")
	}
	for _, want := range []string{"first", "changed"} {
		if err := os.WriteFile(path, []byte(want+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := ref.Read(); err != nil || got != want {
			t.Errorf("Read() = %q, %v, want %q", got, err, want)
		}
	}
	for _, bad := range []string{" \n", "hunter2\nhunter2"} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ref.Read(); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("Read() with %q: err = %v", bad, err)
		}
	}
}

func TestReadSecretEnv(t *testing.T) {
	t.Setenv("LEAVARR_TEST_KEY", "value")
	if got, err := (SecretRef{Env: "LEAVARR_TEST_KEY"}).Read(); err != nil || got != "value" {
		t.Errorf("Read() = %q, %v", got, err)
	}
	t.Setenv("LEAVARR_TEST_KEY", "")
	if _, err := (SecretRef{Env: "LEAVARR_TEST_KEY"}).Read(); err == nil {
		t.Error("an empty variable gave no error")
	}
}
