package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// Read returns the secret. It reads the file every time, so a changed secret
// is picked up without a restart. Errors never contain the secret.
func (s SecretRef) Read() (string, error) {
	var value string
	switch {
	case s.File != "":
		data, err := os.ReadFile(s.File)
		if err != nil {
			return "", fmt.Errorf("read secret: %w", err)
		}
		value = strings.TrimSpace(string(data))
	case s.Env != "":
		value = strings.TrimSpace(os.Getenv(s.Env))
	default:
		return "", errors.New("the secret has no location")
	}
	if value == "" {
		return "", fmt.Errorf("the secret in %s is missing or empty", s)
	}
	if strings.ContainsAny(value, "\r\n") {
		return "", fmt.Errorf("the secret in %s has more than one line", s)
	}
	return value, nil
}

// String returns where the secret is.
func (s SecretRef) String() string {
	if s.File != "" {
		return "file " + s.File
	}
	return "environment variable " + s.Env
}
