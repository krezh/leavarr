// Command leavarr runs the Leavarr server and checks its config file.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/metrics"
	"github.com/krezh/leavarr/internal/rules"
	"github.com/krezh/leavarr/internal/server"
	"github.com/krezh/leavarr/internal/services"
	"github.com/krezh/leavarr/internal/signin"
	"github.com/krezh/leavarr/internal/store"
	"github.com/krezh/leavarr/web"
)

const (
	defaultListenAddr = ":8080"
	readHeaderTimeout = 5 * time.Second
	idleTimeout       = 60 * time.Second
	shutdownTimeout   = 8 * time.Second
	// stopTimeout is how long a removal has to finish what it does to a title.
	stopTimeout     = 20 * time.Second
	recountInterval = time.Hour
)

func main() {
	do := run
	if len(os.Args) == 2 && os.Args[1] == "restore-posters" {
		do = restorePosters
	} else if len(os.Args) > 1 {
		os.Exit(command(os.Args[1:], os.Getenv("LEAVARR_CONFIG"), os.Stdout, os.Stderr))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := do(ctx); err != nil {
		if invalid, ok := errors.AsType[*config.Error](err); ok {
			for _, problem := range invalid.Problems {
				slog.Error("invalid config", "problem", problem)
			}
		} else {
			slog.Error("leavarr stopped", "error", err)
		}
		os.Exit(1)
	}
}

func loadConfig() (*config.Config, error) {
	path := os.Getenv("LEAVARR_CONFIG")
	if path == "" {
		return nil, errors.New("LEAVARR_CONFIG must be the path of the config file")
	}
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	for _, setting := range cfg.Ignored {
		slog.Warn("ignoring a setting in the config", "problem", setting)
	}
	return cfg, nil
}

func restorePosters(ctx context.Context) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	database, err := store.Open(ctx, cfg.Database.URL.Read)
	if err != nil {
		return err
	}
	defer database.Close()
	problems, err := services.RestorePosters(ctx, cfg.Connections.All(), database)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	slog.Info("every original poster is back")
	return nil
}

func run(ctx context.Context) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	assets, err := web.Dist()
	if err != nil {
		return fmt.Errorf("open frontend: %w", err)
	}

	database, err := store.Open(ctx, cfg.Database.URL.Read)
	if err != nil {
		return err
	}
	defer database.Close()

	ctx, cancel := context.WithCancel(ctx)
	loader := services.NewLoader(cfg.Connections.All(), cfg.Rules, database)
	defer func() {
		cancel()
		stopCtx, done := context.WithTimeout(context.Background(), stopTimeout)
		defer done()
		if !loader.Stop(stopCtx) {
			slog.Warn("stopping before everything has finished")
		}
	}()
	if err := loader.Restore(ctx); err != nil {
		slog.Warn("starting without the last load", "error", err)
	}
	var signIn *signin.Service
	if cfg.SignIn != nil {
		signIn = signin.New(*cfg.SignIn, cfg.Connections.All(), database)
	}
	var inbox server.Inbox
	var discord server.Discord
	var discordSignIn *signin.Discord
	if cfg.Notifications != nil {
		if cfg.Notifications.Leavarr != nil {
			inbox = database
		}
		url := ""
		if cfg.SignIn != nil {
			url = cfg.SignIn.URL
		}
		notifier := services.NewNotifier(loader, database, *cfg.Notifications, url)
		if cfg.Notifications.DiscordUsers != nil {
			discord, discordSignIn = notifier, signIn.Discord(*cfg.Notifications.DiscordUsers)
		}
	}
	if len(cfg.Webhooks) > 0 {
		services.NewWebhooks(ctx, loader, database, cfg.Webhooks)
	}
	var removals server.Removals
	if cfg.Removal != nil {
		size, _ := rules.ParseSize(cfg.Removal.MaxSize)
		removals = services.NewRemover(loader, database, services.Limit{Titles: cfg.Removal.MaxTitles, Size: size}, cfg.TimeLeftIcon)
	} else {
		services.RestoreAfterLoad(loader, database)
	}
	var durations []string
	if cfg.Protection != nil {
		durations = cfg.Protection.Durations
	}
	handler, err := server.New(server.Options{
		Assets:        assets,
		Connections:   cfg.Connections.Names(),
		Rules:         cfg.Rules,
		DrawsTimeLeft: cfg.TimeLeftIcon != nil,
		Durations:     durations,
		State:         loader.State,
		Refresh:       func() { loader.LoadAgain(ctx) },
		Poster:        loader.Poster,
		People:        loader,
		Access:        database,
		Removals:      removals,
		Inbox:         inbox,
		Discord:       discord,
		DiscordSignIn: discordSignIn,
		Keys:          database,
		SignIn:        signIn,
	})
	if err != nil {
		return err
	}

	addr := cmp.Or(os.Getenv("LEAVARR_LISTEN_ADDR"), defaultListenAddr)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	if signIn == nil {
		if tcp, ok := listener.Addr().(*net.TCPAddr); !ok || !tcp.IP.IsLoopback() {
			_ = listener.Close()
			return errors.New("without sign_in in the config, LEAVARR_LISTEN_ADDR must only be reachable from this computer, such as 127.0.0.1:8080")
		}
		slog.Warn("sign-in is off, so everyone on this computer is an admin")
	}
	httpServer := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}
	serveErr := make(chan error, 2)
	// Whoever can open the metrics can read them, so they have their own port.
	if addr := os.Getenv("LEAVARR_METRICS_ADDR"); addr != "" {
		metricsListener, err := net.Listen("tcp", addr)
		if err != nil {
			return errors.Join(fmt.Errorf("serve the metrics: %w", err), listener.Close())
		}
		metricsServer := &http.Server{
			Handler:           metrics.New(database, loader.State, cfg.Rules),
			ReadHeaderTimeout: readHeaderTimeout,
			IdleTimeout:       idleTimeout,
		}
		defer func() { _ = metricsServer.Close() }()
		go func() { serveErr <- metricsServer.Serve(metricsListener) }()
		slog.Info("serving metrics", "address", metricsListener.Addr().String())
	}
	go func() { serveErr <- httpServer.Serve(listener) }()
	slog.Info("listening", "address", listener.Addr().String())
	go loader.Load(ctx)
	if period, ok := rules.ParsePeriod(cfg.LoadEvery); ok {
		go repeat(ctx, period.After, func() { loader.Load(ctx) })
	}
	go repeat(ctx, func(t time.Time) time.Time { return t.Add(recountInterval) }, func() {
		if err := loader.Recount(ctx); err != nil && ctx.Err() == nil {
			slog.Error("can't apply the rules again", "error", err)
		}
	})

	var failure error
	select {
	case failure = <-serveErr:
	case <-ctx.Done():
	}
	slog.Info("shutting down")
	shutdownCtx, done := context.WithTimeout(context.Background(), shutdownTimeout)
	defer done()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		return errors.Join(failure, fmt.Errorf("shut down: %w", err), httpServer.Close())
	}
	return failure
}

// repeat calls do again and again until the context ends. Next returns when it
// is due after a call that started at the given time.
func repeat(ctx context.Context, next func(time.Time) time.Time, do func()) {
	due := next(time.Now())
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(due)):
			due = next(time.Now())
			do()
		}
	}
}
