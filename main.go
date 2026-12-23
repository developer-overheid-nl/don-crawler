package main

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/developer-overheid-nl/don-crawler/cmd"
	"github.com/developer-overheid-nl/don-crawler/internal/config"
	applog "github.com/developer-overheid-nl/don-crawler/internal/logging"
	"github.com/developer-overheid-nl/don-register-common/v2/env"
	commonlogging "github.com/developer-overheid-nl/don-register-common/v2/logging"
)

const applicationName = "don-crawler"

func main() {
	os.Exit(run())
}

func init() {
	logger, err := commonlogging.NewJSONLogger(os.Stdout, applicationName, "info")
	if err != nil {
		panic(fmt.Sprintf("configure bootstrap logging: %v", err))
	}

	slog.SetDefault(logger)
}

func run() int {
	// Load .env into the process environment if present. Variables that are
	// already set are not overridden.
	if err := env.Load(); err != nil {
		applog.Event("application", "load_environment").WithError(err).Warn(".env not loaded")
	}

	cfg, err := config.FromEnv()
	if err != nil {
		applog.Event("application", "read_config").WithError(err).Error("Configuration is invalid")

		return 1
	}

	config.Set(cfg)

	logFile, err := configureLogging(os.Stdout)
	if err != nil {
		applog.Event("application", "configure_logging").WithError(err).Error("Logging could not be configured")

		return 1
	}

	defer func() {
		if err := logFile.Close(); err != nil {
			applog.Event("application", "close_log_output").WithError(err).Warn("Log output could not be closed")
		}
	}()

	if cfg.EnableFileLog && cfg.LogFile != "" {
		applog.Event("application", "configure_logging").
			WithField("log_file", cfg.LogFile).
			Info("File logging enabled")
	}

	applog.Event("application", "configure_data_directory").
		WithField("data_directory", cfg.DataDir).
		Debug("Data directory configured")

	if err := cmd.Execute(); err != nil {
		return 1
	}

	return 0
}

func configureLogging(console io.Writer) (io.Closer, error) {
	cfg := config.Get()

	logger, err := commonlogging.NewJSONLogger(
		console,
		applicationName,
		cfg.LogLevel,
	)
	if err != nil {
		return nil, fmt.Errorf("configure shared logger: %w", err)
	}

	logPath := strings.TrimSpace(cfg.LogFile)
	if logPath == "" || !cfg.EnableFileLog {
		slog.SetDefault(logger)

		return io.NopCloser(strings.NewReader("")), nil
	}

	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("unable to open log file %s: %w", logPath, err)
	}

	logger, err = commonlogging.NewJSONLogger(
		io.MultiWriter(console, f),
		applicationName,
		cfg.LogLevel,
	)
	if err != nil {
		_ = f.Close()

		return nil, fmt.Errorf("configure shared file logger: %w", err)
	}

	slog.SetDefault(logger)

	return f, nil
}
