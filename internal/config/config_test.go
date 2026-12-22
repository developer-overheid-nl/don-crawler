package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var allKeys = []string{
	"DATADIR", "ACTIVITY_DAYS", "ENABLE_FILE_LOG", "CLEANUP_GIT_CLONES",
	"LOG_LEVEL", "LOG_FILE", "API_BASEURL", "API_X_API_KEY",
}

func clearEnv(t *testing.T) {
	t.Helper()

	for _, key := range allKeys {
		t.Setenv(key, "")
	}
}

func TestFromEnvDefaults(t *testing.T) {
	clearEnv(t)

	cfg, err := FromEnv()
	require.NoError(t, err)
	assert.Equal(t, Defaults(), cfg)
	assert.Equal(t, Config{
		DataDir:          "/app/data",
		ActivityDays:     60,
		EnableFileLog:    false,
		CleanupGitClones: true,
		LogLevel:         "info",
	}, cfg)
}

func TestFromEnvReadsValues(t *testing.T) {
	clearEnv(t)
	t.Setenv("DATADIR", "/tmp/data")
	t.Setenv("ACTIVITY_DAYS", "30")
	t.Setenv("ENABLE_FILE_LOG", "true")
	t.Setenv("CLEANUP_GIT_CLONES", "false")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("LOG_FILE", "/tmp/crawler.log")
	t.Setenv("API_BASEURL", "http://localhost:1337/v1/")
	t.Setenv("API_X_API_KEY", "test-key")

	cfg, err := FromEnv()
	require.NoError(t, err)
	assert.Equal(t, Config{
		DataDir:          "/tmp/data",
		ActivityDays:     30,
		EnableFileLog:    true,
		CleanupGitClones: false,
		LogLevel:         "debug",
		LogFile:          "/tmp/crawler.log",
		APIBaseURL:       "http://localhost:1337/v1/",
		APIXAPIKey:       "test-key",
	}, cfg)
}

func TestFromEnvRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		key, value string
	}{
		{"ACTIVITY_DAYS", "zestig"},
		{"ACTIVITY_DAYS", "60.5"},
		{"ENABLE_FILE_LOG", "ja"},
		{"CLEANUP_GIT_CLONES", "misschien"},
	}

	for _, tt := range tests {
		t.Run(tt.key+"="+tt.value, func(t *testing.T) {
			clearEnv(t)
			t.Setenv(tt.key, tt.value)

			_, err := FromEnv()
			require.Error(t, err)
			assert.ErrorContains(t, err, tt.key)
		})
	}
}

func TestFromEnvReportsAllInvalidValues(t *testing.T) {
	clearEnv(t)
	t.Setenv("ACTIVITY_DAYS", "x")
	t.Setenv("CLEANUP_GIT_CLONES", "y")

	_, err := FromEnv()
	require.Error(t, err)
	assert.ErrorContains(t, err, "ACTIVITY_DAYS")
	assert.ErrorContains(t, err, "CLEANUP_GIT_CLONES")
}

func TestSetAndRestore(t *testing.T) {
	assert.Equal(t, Defaults(), Get())

	cfg := Defaults()
	cfg.DataDir = "/elders"
	restore := Set(cfg)
	assert.Equal(t, "/elders", Get().DataDir)

	restore()
	assert.Equal(t, Defaults(), Get())
}
