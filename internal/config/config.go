// Package config leest de runtimeconfiguratie van de crawler één keer uit
// omgevingsvariabelen en maakt die centraal beschikbaar.
package config

import (
	"errors"
	"sync/atomic"

	"github.com/developer-overheid-nl/don-register-common/v2/env"
)

// Standaardwaarden voor variabelen die niet gezet of leeg zijn.
const (
	DefaultDataDir          = "/app/data"
	DefaultActivityDays     = 60
	DefaultEnableFileLog    = false
	DefaultCleanupGitClones = true
	DefaultLogLevel         = "info"
)

// Config bevat de runtimeconfiguratie van de crawler.
type Config struct {
	DataDir          string // DATADIR
	ActivityDays     int    // ACTIVITY_DAYS
	EnableFileLog    bool   // ENABLE_FILE_LOG
	CleanupGitClones bool   // CLEANUP_GIT_CLONES
	LogLevel         string // LOG_LEVEL
	LogFile          string // LOG_FILE
	APIBaseURL       string // API_BASEURL
	APIXAPIKey       string // API_X_API_KEY
}

// Defaults geeft de configuratie zonder omgevingsvariabelen.
func Defaults() Config {
	return Config{
		DataDir:          DefaultDataDir,
		ActivityDays:     DefaultActivityDays,
		EnableFileLog:    DefaultEnableFileLog,
		CleanupGitClones: DefaultCleanupGitClones,
		LogLevel:         DefaultLogLevel,
	}
}

// FromEnv leest de configuratie uit omgevingsvariabelen. Een ongeldige
// numerieke of boolean waarde geeft een fout.
func FromEnv() (Config, error) {
	activityDays, errActivityDays := env.Int("ACTIVITY_DAYS", DefaultActivityDays)
	enableFileLog, errEnableFileLog := env.Bool("ENABLE_FILE_LOG", DefaultEnableFileLog)
	cleanupGitClones, errCleanup := env.Bool("CLEANUP_GIT_CLONES", DefaultCleanupGitClones)

	if err := errors.Join(errActivityDays, errEnableFileLog, errCleanup); err != nil {
		return Config{}, err
	}

	return Config{
		DataDir:          env.String("DATADIR", DefaultDataDir),
		ActivityDays:     activityDays,
		EnableFileLog:    enableFileLog,
		CleanupGitClones: cleanupGitClones,
		LogLevel:         env.String("LOG_LEVEL", DefaultLogLevel),
		LogFile:          env.String("LOG_FILE", ""),
		APIBaseURL:       env.String("API_BASEURL", ""),
		APIXAPIKey:       env.String("API_X_API_KEY", ""),
	}, nil
}

var current atomic.Pointer[Config]

func init() {
	cfg := Defaults()
	current.Store(&cfg)
}

// Get geeft de actieve configuratie. Zolang Set niet is aangeroepen zijn dat
// de standaardwaarden.
func Get() Config {
	return *current.Load()
}

// Set maakt cfg de actieve configuratie en geeft een functie terug die de
// vorige configuratie herstelt (handig in tests).
func Set(cfg Config) func() {
	previous := current.Swap(&cfg)

	return func() { current.Store(previous) }
}
