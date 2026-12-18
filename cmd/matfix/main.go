package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/ilamparithi-in/matfix/internal/account"
	"github.com/ilamparithi-in/matfix/internal/admin"
	"github.com/ilamparithi-in/matfix/internal/api"
	"github.com/ilamparithi-in/matfix/internal/bus"
	"github.com/ilamparithi-in/matfix/internal/config"
	"github.com/ilamparithi-in/matfix/internal/correlation"
	"github.com/ilamparithi-in/matfix/internal/engine"
	"github.com/ilamparithi-in/matfix/internal/observability"
	"github.com/ilamparithi-in/matfix/internal/persistence"
	"github.com/ilamparithi-in/matfix/internal/queue"
	"github.com/ilamparithi-in/matfix/internal/submission"
	"github.com/ilamparithi-in/matfix/internal/version"
	"github.com/ilamparithi-in/matfix/internal/webhook"
	"github.com/ilamparithi-in/matfix/internal/worker"
)

func main() {
	// # Flags

	configFile := flag.String("config", "matfix.yaml", "path to YAML config file")
	logLevel := flag.String("log-level", "", "override log level (debug|info|warn|error)")
	showVersion := flag.Bool("version", false, "print build version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("matfix %s\n", version.Full())
		return
	}

	err := runLifecycle(func(stopCh <-chan struct{}, ready func()) error {
		return runDaemon(*configFile, *logLevel, stopCh, ready)
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "matfix: %v\n", err)
		os.Exit(1)
	}
}

func runDaemon(configFile, logLevel string, stopCh <-chan struct{}, ready func()) error {
	// # Config

	cfg, err := config.Load(configFile)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if logLevel != "" {
		cfg.Logging.Level = logLevel
	}
	if err := config.Validate(cfg); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}

	// # Observability - set up logging first so all subsequent output is structured

	closeLog, err := observability.Setup(cfg.Logging)
	if err != nil {
		return fmt.Errorf("setup logging: %w", err)
	}
	defer func() {
		if err := closeLog(); err != nil {
			fmt.Fprintf(os.Stderr, "matfix: close log file: %v\n", err)
		}
	}()

	// # Persistence

	db, err := persistence.Open(cfg.Database)
	if err != nil {
		slog.Error("matfix: open database", "error", err)
		return fmt.Errorf("open database: %w", err)
	}
	if err := persistence.Migrate(db.SQL()); err != nil {
		slog.Error("matfix: run migrations", "error", err)
		_ = db.Close()
		return fmt.Errorf("run migrations: %w", err)
	}
	stores := db.Stores()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// # Queue

	queueMgr := queue.New(queue.Config{
		Store:  stores.Queue,
		Policy: cfg.RetryPolicy,
	})
	if err := queueMgr.RecoverOnStartup(ctx); err != nil {
		slog.Error("matfix: queue crash recovery failed", "error", err)
		_ = db.Close()
		return fmt.Errorf("queue crash recovery failed: %w", err)
	}

	// # Event Bus

	eventBus := bus.NewLocalBus()

	// # Accounts

	accounts := account.New(*cfg, db, eventBus)
	if err := accounts.StartAll(ctx); err != nil {
		slog.Error("matfix: all accounts failed to start", "error", err)
		_ = db.Close()
		return fmt.Errorf("all accounts failed to start: %w", err)
	}

	// clientLookup satisfies both worker.ClientLookup and submission.ClientLookup.
	clientLookup := func(accountID string) (*engine.Client, bool) {
		actx := accounts.Get(accountID)
		if actx == nil || !actx.IsAvailable() {
			return nil, false
		}
		return actx.Client(), true
	}

	// # Worker Pool

	accountIDs := make([]string, 0, len(cfg.Accounts))
	for _, a := range cfg.Accounts {
		accountIDs = append(accountIDs, a.ID)
	}
	workers := worker.New(worker.Config{
		Accounts:    accountIDs,
		Manager:     queueMgr,
		Clients:     worker.ClientLookup(clientLookup),
		Bus:         eventBus,
		Concurrency: cfg.Queue.Concurrency,
	})
	workers.Start(ctx)

	// # Submission

	submissionMgr := submission.New(submission.Config{
		Accounts: cfg.Accounts,
		Queue:    queueMgr,
		Clients:  submission.ClientLookup(clientLookup),
		Store:    stores.Queue,
	})

	// # Correlation

	correlationMgr := correlation.New(correlation.Config{
		Bus:   eventBus,
		Store: stores.Correlation,
	})
	go correlationMgr.Start(ctx)

	// # Webhooks

	webhookMgr, err := webhook.NewManager(webhook.Config{
		FilePath:       cfg.Webhooks.File,
		Store:          stores.Webhook,
		Bus:            eventBus,
		DefaultTimeout: time.Duration(cfg.Webhooks.DefaultTimeout),
		Concurrency:    cfg.Webhooks.Concurrency,
	})
	if err != nil {
		slog.Error("matfix: webhook manager initialization failed", "error", err)
		workers.Stop()
		accounts.StopAll()
		_ = db.Close()
		return fmt.Errorf("webhook manager initialization failed: %w", err)
	}
	webhookMgr.Start(ctx)

	// # Admin Socket / Named Pipe Server

	adminSrv := admin.New(admin.Config{
		SocketPath:  cfg.Admin.SocketPath,
		Accounts:    accounts,
		APIKeyStore: stores.APIKey,
		QueueStore:  stores.Queue,
		QueueMgr:    queueMgr,
		CorrStore:   stores.Correlation,
		Correlation: correlationMgr,
		Webhooks:    webhookMgr,
	})
	go func() {
		if err := adminSrv.Start(); err != nil {
			slog.Error("matfix: admin server error", "error", err)
		}
	}()

	// # HTTP API Server

	apiSrv := api.New(api.Config{
		BindAddr:    cfg.Server.BindAddr,
		Submission:  submissionMgr,
		Correlation: correlationMgr,
		Accounts:    accounts,
		APIKeyStore: stores.APIKey,
		QueueStore:  stores.Queue,
		CorrStore:   stores.Correlation,
	})
	go func() {
		if err := apiSrv.Start(); err != nil {
			slog.Error("matfix: api server error", "error", err)
		}
	}()

	slog.Info("matfix: startup complete")
	if ready != nil {
		ready()
	}

	<-stopCh
	shutdown(apiSrv, adminSrv, webhookMgr, workers, accounts, db)
	return nil
}
