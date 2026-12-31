package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"time"

	"anchor/internal/buildinfo"
	"anchor/internal/coapcontrol"
	"anchor/internal/db"
	"anchor/internal/domain"
	"anchor/internal/fota"
	"anchor/internal/mqtt"
	"anchor/internal/web"
)

const defaultHTTPAddr = ":8080"

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	slog.Info("starting app", "version", buildinfo.Version)

	ctx := context.Background()

	store, err := db.Open(ctx, dbConfigFromEnv())
	if err != nil {
		slog.Error("init db", "err", err)
		os.Exit(1)
	}
	defer store.Close()

	if err := ensureBootstrapData(ctx, store); err != nil {
		slog.Error("bootstrap data", "err", err)
		os.Exit(1)
	}

	fotaKey, err := store.FOTASigningKey(ctx)
	if err != nil {
		slog.Error("load firmware signing key", "err", err)
		os.Exit(1)
	}
	fotaURLs := fota.New(os.Getenv("ANCHOR_FOTA_DOWNLOAD_BASE_URL"), fotaKey)
	allowUnsignedFirmware, err := boolFromEnv("ANCHOR_FOTA_ALLOW_UNSIGNED")
	if err != nil {
		slog.Error("configure firmware downloads", "err", err)
		os.Exit(1)
	}
	if allowUnsignedFirmware {
		slog.Warn("anyone can download firmware while ANCHOR_FOTA_ALLOW_UNSIGNED is set; unset it once the tasks sent before the upgrade are finished")
	}

	mqttCallbackSecret := os.Getenv("ANCHOR_MQTT_CALLBACK_SECRET")
	if err := web.ValidateMQTTCallbackSecret(mqttCallbackSecret); err != nil {
		slog.Error("configure MQTT callbacks", "err", err)
		os.Exit(1)
	}

	mqttManager := mqtt.NewManager(store, fotaURLs, slog.Default())
	if err := mqttManager.Start(ctx); err != nil {
		slog.Error("start mqtt integration", "err", err)
	}
	defer mqttManager.Close()

	if err := configureCoAPIntegration(ctx, store); err != nil {
		slog.Error("configure CoAP integration", "err", err)
		os.Exit(1)
	}
	coapManager := coapcontrol.NewSwitcher(fotaURLs)
	if coapConfig, err := store.CoAPIntegration(ctx); err == nil {
		if err = coapManager.ApplyCoAPIntegration(ctx, coapConfig); err != nil {
			slog.Error("start CoAP integration", "err", err)
			os.Exit(1)
		}
	}

	server := newHTTPServer(envOrDefault("ANCHOR_HTTP_ADDR", defaultHTTPAddr), web.NewServer(store, web.ServerConfig{
		FOTAURLs:               fotaURLs,
		AllowUnsignedFirmware:  allowUnsignedFirmware,
		MQTTCallbackSecret:     mqttCallbackSecret,
		CVEScanWorkerEnabled:   true,
		CVEScannerPath:         os.Getenv("ANCHOR_GRYPE_PATH"),
		MQTTIntegrationRuntime: mqttManager,
		CoAPTaskPublisher:      coapManager,
		CoAPIntegrationRuntime: coapManager,
		CoAPInvalidator:        coapManager,
	}))

	slog.Info("app started", "addr", server.Addr)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		slog.Error("server stopped unexpectedly", "err", err)
		os.Exit(1)
	}
}

// newHTTPServer closes idle connections. It sets no global read or write timeout
// because those would cut event streams, firmware downloads and large uploads.
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
}

func configureCoAPIntegration(ctx context.Context, store *db.Store) error {
	enabledValue, hasEnabled := os.LookupEnv("ANCHOR_COAP_ENABLED")
	frontendURL, hasURL := os.LookupEnv("ANCHOR_COAP_FRONTEND_URL")
	token, hasToken := os.LookupEnv("COAP_INTERNAL_BEARER_TOKEN")
	if !hasEnabled && !hasURL && !hasToken {
		return nil
	}

	config, err := store.CoAPIntegration(ctx)
	if errors.Is(err, db.ErrNotFound) {
		config = domain.CoAPIntegrationConfig{}
	} else if err != nil {
		return err
	}
	if hasEnabled {
		parsed, err := strconv.ParseBool(enabledValue)
		if err != nil {
			return fmt.Errorf("ANCHOR_COAP_ENABLED must be true or false: %w", err)
		}
		config.Enabled = parsed
	}
	if hasURL {
		config.FrontendURL = frontendURL
	}
	if hasToken && token != "" {
		config.BearerToken = token
	}
	return store.SaveCoAPIntegration(ctx, config)
}

func boolFromEnv(key string) (bool, error) {
	value := os.Getenv(key)
	if value == "" {
		return false, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s must be true or false: %w", key, err)
	}
	return parsed, nil
}

func dbConfigFromEnv() db.Config {
	dialect := db.Dialect(envOrDefault("ANCHOR_DB_DIALECT", string(db.DialectSQLite)))
	dsn := os.Getenv("ANCHOR_DB_DSN")
	if dsn == "" && dialect == db.DialectSQLite {
		dsn = envOrDefault("ANCHOR_DB_PATH", "anchor.db")
	}

	return db.Config{
		Dialect: dialect,
		DSN:     dsn,
	}
}

func envOrDefault(key, fallback string) string {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	return value
}
