package main

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/igeargeek/sales-system-api/internal/config"
)

func TestLocalStorageWarning(t *testing.T) {
	prod := &config.Config{AppEnv: "production", StorageBackend: "local"}

	assert.Contains(t, localStorageWarning(prod, "/app/uploads", ""), "wiped on every redeploy")
	assert.Contains(t, localStorageWarning(&config.Config{AppEnv: "production"}, "/app/uploads", ""), "/app/uploads", "empty backend means local")

	assert.Empty(t, localStorageWarning(prod, "/app/uploads", "/app/uploads"), "a volume on the upload dir")
	assert.Empty(t, localStorageWarning(prod, "/app/uploads", "/app"), "a volume over its parent")
	assert.NotEmpty(t, localStorageWarning(prod, "/app/uploads", "/data"), "a volume elsewhere")
	assert.NotEmpty(t, localStorageWarning(prod, "/app/uploads-old", "/app/uploads"), "a sibling path is not covered")

	assert.Empty(t, localStorageWarning(&config.Config{AppEnv: "development", StorageBackend: "local"}, "/app/uploads", ""))
	assert.Empty(t, localStorageWarning(&config.Config{AppEnv: "production", StorageBackend: "s3"}, "/app/uploads", ""))
}

func TestSignInWarnings(t *testing.T) {
	t.Run("google only, set up", func(t *testing.T) {
		assert.Empty(t, signInWarnings(&config.Config{AppEnv: "production", GoogleClientID: "id"}))
	})
	t.Run("password sign-in on in development", func(t *testing.T) {
		assert.Empty(t, signInWarnings(&config.Config{AppEnv: "development", PasswordLoginEnabled: true}))
	})
	t.Run("emergency password mode in production", func(t *testing.T) {
		w := signInWarnings(&config.Config{AppEnv: "production", PasswordLoginEnabled: true, GoogleClientID: "id"})
		if assert.Len(t, w, 1) {
			assert.Contains(t, w[0], "PASSWORD_LOGIN_ENABLED=true outside development")
		}
	})
	t.Run("nobody can sign in", func(t *testing.T) {
		w := signInWarnings(&config.Config{AppEnv: "production"})
		if assert.Len(t, w, 1) {
			assert.Contains(t, w[0], "nobody can sign in")
		}
	})
}
