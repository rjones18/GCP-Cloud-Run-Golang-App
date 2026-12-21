package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	secretmanager "cloud.google.com/go/secretmanager/apiv1"
	secretmanagerpb "cloud.google.com/go/secretmanager/apiv1/secretmanagerpb"
)

// "latest" so rotating the key only needs a new secret version and a redeploy, not a code change.
const openWeatherKeySecret = "projects/alert-flames-286515/secrets/open-weather-api-key/versions/latest"

// version is set at build time (-ldflags "-X main.version=<commit>") and stamped on asset URLs.
var version = "dev"

func accessSecretVersion(ctx context.Context, secretName string) (string, error) {
	client, err := secretmanager.NewClient(ctx)
	if err != nil {
		return "", err
	}
	defer client.Close()

	result, err := client.AccessSecretVersion(ctx, &secretmanagerpb.AccessSecretVersionRequest{Name: secretName})
	if err != nil {
		return "", err
	}
	return string(result.Payload.Data), nil
}

// newLogger writes JSON lines Cloud Logging understands ("severity" and "message" fields).
func newLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			switch a.Key {
			case slog.LevelKey:
				a.Key = "severity"
			case slog.MessageKey:
				a.Key = "message"
			}
			return a
		},
	}))
}

func main() {
	logger := newLogger()
	ctx := context.Background()

	// Local development can pass the key directly; Cloud Run reads it from Secret Manager.
	apiKey := os.Getenv("OPENWEATHER_API_KEY")
	if apiKey == "" {
		var err error
		if apiKey, err = accessSecretVersion(ctx, openWeatherKeySecret); err != nil {
			logger.Error("failed to access OpenWeather API key secret", "error", err)
			os.Exit(1)
		}
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	server := &http.Server{
		Addr:              ":" + port,
		Handler:           NewServer(NewWeatherClient(apiKey), version, logger).Routes(),
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// Cloud Run sends SIGTERM before stopping an instance: finish in-flight requests first.
	go func() {
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, syscall.SIGTERM, os.Interrupt)
		<-stop
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()

	logger.Info("ClimateCanvas listening", "port", port, "version", version)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("server stopped", "error", err)
		os.Exit(1)
	}
}
