package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"heyblog-api/internal/domain/site"
	"heyblog-api/internal/features/announcement"
	"heyblog-api/internal/features/apikey"
	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/features/databasebackup"
	"heyblog-api/internal/features/dataimport"
	"heyblog-api/internal/features/deploymentstatus"
	"heyblog-api/internal/features/exampleapi"
	"heyblog-api/internal/features/publicview"
	"heyblog-api/internal/features/siteaudit"
	"heyblog-api/internal/features/sitemanagement"
	"heyblog-api/internal/features/sitestats"
	"heyblog-api/internal/features/taskcenter"
	"heyblog-api/internal/features/taxonomy"
	"heyblog-api/internal/infrastructure/mail"
	"heyblog-api/internal/platform/config"
	"heyblog-api/internal/platform/httpapi"
)

type runtimeDependencies interface {
	httpapi.Readiness
	PublicViews() publicview.Reader
	DatabasePool() *pgxpool.Pool
	BackupJobs() *databasebackup.Jobs
	BackupUploads() *databasebackup.Uploads
	RedisClient() *redis.Client
	Mail() mail.Sender
	Verification() *mail.VerificationMailer
	Close() error
}

type managedHTTPServer interface {
	Serve(net.Listener) error
	Shutdown(context.Context) error
	Close() error
}

type applicationOperations struct {
	maintenance      func(context.Context, *pgxpool.Pool, config.Config, *slog.Logger) func()
	listen           func(string, string) (net.Listener, error)
	openDependencies func(context.Context, config.Config) (runtimeDependencies, error)
	newHandler       func(httpapi.Options, runtimeDependencies, config.Config) (http.Handler, error)
	newServer        func(http.Handler) managedHTTPServer
}

func Run(ctx context.Context, configuration config.Config, logger *slog.Logger) error {
	return run(ctx, configuration, logger, applicationOperations{
		maintenance: startTaskMaintenance,
		listen:      net.Listen,
		openDependencies: func(ctx context.Context, configuration config.Config) (runtimeDependencies, error) {
			return Open(ctx, configuration, logger)
		},
		newHandler: func(options httpapi.Options, dependencies runtimeDependencies, configuration config.Config) (http.Handler, error) {
			return newApplicationHandler(options, dependencies, configuration)
		},
		newServer: func(handler http.Handler) managedHTTPServer {
			return newHTTPServer(ctx, configuration, handler, logger)
		},
	})
}

func run(ctx context.Context, configuration config.Config, logger *slog.Logger, operations applicationOperations) (resultErr error) {
	dependencies, err := operations.openDependencies(ctx, configuration)
	if err != nil {
		return withStage("dependencies_open", err)
	}
	defer func() {
		if err := dependencies.Close(); err != nil {
			resultErr = errors.Join(resultErr, withStage("dependencies_close", err))
		}
	}()
	logger.InfoContext(ctx, "application dependencies ready", "event", "dependencies_ready")

	if configuration.Mode == config.ModeProduction || configuration.Edge.DevelopmentKeyPath != "" {
		edge := &configuration.Edge
		edge.MasterKey, err = taskcenter.NewRepository(dependencies.DatabasePool(), time.Now).ResolveSigningMaster(ctx, edge.DevelopmentKeyPath, edge.MasterKey)
		if errors.Is(err, taskcenter.ErrRestoreMaster) {
			edge.RestoreMaster = true
			logger.ErrorContext(ctx, "Restore the original signing master key and restart the API", "event", "master_key_restore")
		} else if err != nil {
			return withStage("signing_master", err)
		}
	}
	health := httpapi.NewHealth(dependencies, configuration.Health.ReadinessTimeout)
	handler, err := operations.newHandler(httpapi.Options{
		Mode:             configuration.Mode,
		HTTP:             configuration.HTTP,
		Logger:           logger,
		Health:           health,
		HealthcheckToken: configuration.HealthcheckToken,
		WebToken:         configuration.WebToken,
	}, dependencies, configuration)
	if err != nil {
		return withStage("router_build", err)
	}
	server := operations.newServer(handler)

	listener, err := operations.listen("tcp", configuration.ListenAddress())
	if err != nil {
		return withStage("listener_bind", err)
	}
	if operations.maintenance != nil {
		stop := operations.maintenance(ctx, dependencies.DatabasePool(), configuration, logger)
		defer stop()
	}
	listenerOwnedByServer := false
	defer func() {
		if !listenerOwnedByServer {
			resultErr = errors.Join(resultErr, withStage("listener_close", listener.Close()))
		}
	}()
	logger.InfoContext(ctx, "HTTP listener bound",
		"event", "listener_bound",
		"address", configuration.ListenAddress(),
	)
	listenerOwnedByServer = true
	serverErrors := make(chan error, 1)
	go func() {
		serverErrors <- server.Serve(listener)
	}()
	logger.InfoContext(ctx, "API server started",
		"event", "server_started",
		"address", configuration.ListenAddress(),
	)

	select {
	case serveErr := <-serverErrors:
		if !errors.Is(serveErr, http.ErrServerClosed) {
			return withStage("http_serve", serveErr)
		}
		return nil
	case <-ctx.Done():
		health.BeginDrain()
		logger.Info("API server draining",
			"event", "server_draining",
			"drain_delay_ms", configuration.Health.DrainDelay.Milliseconds(),
		)
	}
	if configuration.Health.DrainDelay > 0 {
		drainTimer := time.NewTimer(configuration.Health.DrainDelay)
		select {
		case <-drainTimer.C:
		case serveErr := <-serverErrors:
			drainTimer.Stop()
			if !errors.Is(serveErr, http.ErrServerClosed) {
				return withStage("http_drain", serveErr)
			}
			return nil
		}
	}

	shutdownContext, cancel := context.WithTimeout(context.Background(), configuration.HTTP.ShutdownTimeout)
	defer cancel()
	shutdownErr := server.Shutdown(shutdownContext)
	if shutdownErr != nil {
		logger.Error("graceful HTTP shutdown failed",
			"event", "shutdown_failed",
			"error_type", fmt.Sprintf("%T", shutdownErr),
		)
		closeErr := server.Close()
		resultErr = errors.Join(
			withStage("http_shutdown", shutdownErr),
			withStage("http_force_close", closeErr),
		)
	}
	if serveErr := <-serverErrors; !errors.Is(serveErr, http.ErrServerClosed) {
		resultErr = errors.Join(resultErr, withStage("http_shutdown_serve", serveErr))
	}
	logger.Info("API server stopped", "event", "server_stopped")
	return resultErr
}

func newApplicationHandler(options httpapi.Options, dependencies runtimeDependencies, configuration config.Config) (http.Handler, error) {
	options.BodyLimitOverrides = dataimport.BodyLimitOverrides()
	options.BodyLimitOverrides[httpapi.Route{Method: "POST", Path: "/api/internal/v1/tasks/targets/:id/report"}] = 2 << 20
	for route, limit := range databasebackup.BodyLimitOverrides() {
		options.BodyLimitOverrides[route] = limit
	}
	router, err := httpapi.NewRouter(options)
	if err != nil {
		return nil, err
	}
	publicview.RegisterRoutes(router.API, options.WebToken, dependencies.PublicViews())
	keyService := apikey.NewService(apikey.NewRepository(dependencies.DatabasePool()), time.Now)
	sitestats.RegisterRoutes(router.API, sitestats.New(dependencies.DatabasePool(), options.Logger), options.WebToken, dependencies.RedisClient())
	exampleapi.RegisterRoutes(router.API, keyService)
	service := dataimport.NewService(dataimport.NewRepository(dependencies.DatabasePool()), site.NewShortID)
	dataimport.RegisterRoutes(router.API, service, keyService, options.Logger)
	authService := auth.NewService(auth.Dependencies{Pool: dependencies.DatabasePool(), Redis: dependencies.RedisClient(), MailSender: dependencies.Mail(), VerificationMailer: dependencies.Verification(), Config: auth.Config{
		AccessSecret: configuration.Auth.AccessSecret, RefreshSecret: configuration.Auth.RefreshSecret, AccessTTL: configuration.Auth.AccessTTL, RefreshTTL: configuration.Auth.RefreshTTL,
		VerificationTTL: configuration.Auth.VerificationTTL, PasswordResetTTL: configuration.Auth.PasswordResetTTL, WebBaseURL: configuration.Auth.WebBaseURL, CookieDomain: configuration.Auth.CookieDomain,
		GithubClientID: configuration.Auth.GithubClientID, GithubClientSecret: configuration.Auth.GithubClientSecret, GithubScope: configuration.Auth.GithubScope,
		BlogsClubClientID: configuration.Auth.BlogsClubClientID, BlogsClubClientSecret: configuration.Auth.BlogsClubClientSecret,
		MailFrom: configuration.Mail.Senders.Verification.Address,
	}})
	if err := auth.RegisterRoutes(router.API, authService, options.WebToken); err != nil {
		return nil, err
	}
	databasebackup.RegisterRoutes(router.API, databasebackup.New(dependencies.DatabasePool()), dependencies.BackupJobs(), authService, options.WebToken, options.Logger, dependencies.BackupUploads())
	if err := announcement.RegisterRoutes(router.API, announcement.NewService(announcement.NewRepository(dependencies.DatabasePool()), authService), options.WebToken); err != nil {
		return nil, err
	}
	if err := auth.RegisterAPIKeyManagementRoutes(router.API, authService, keyService, options.WebToken, options.Logger); err != nil {
		return nil, err
	}
	if err := taxonomy.RegisterRoutes(router.API, taxonomy.NewService(dependencies.DatabasePool(), authService), options.WebToken); err != nil {
		return nil, err
	}
	auditService := siteaudit.NewService(siteaudit.Dependencies{
		Repository: siteaudit.NewRepository(dependencies.DatabasePool()),
		Auth:       authService,
		NewShortID: site.NewShortID,
		Mailer:     mail.NewSubmissionMailer(dependencies.Mail(), configuration.Mail.Senders.Submission.Address),
		Logger:     options.Logger,
	})
	if err := siteaudit.RegisterRoutes(router.API, auditService, options.WebToken, dependencies.RedisClient()); err != nil {
		return nil, err
	}
	siteaudit.RegisterAnnotationRoutes(router.API, siteaudit.NewRepository(dependencies.DatabasePool()), authService, options.WebToken)
	siteaudit.RegisterAccountRoutes(router.API, siteaudit.NewAccountService(siteaudit.NewRepository(dependencies.DatabasePool()), auditService), options.WebToken, dependencies.RedisClient())
	claimRepository := sitemanagement.NewRepository(dependencies.DatabasePool())
	attachmentManager := attachmentManagerFromDependencies(dependencies)
	if attachmentManager == nil {
		attachmentManager, err = sitemanagement.NewAttachmentManager(claimRepository, configuration.BackupCOS)
		if err != nil {
			return nil, err
		}
	}
	taskRepository := registerTaskCenter(router.API, dependencies.DatabasePool(), dependencies.RedisClient(), authService, configuration, options.Logger)
	siteaudit.RegisterSiteChecks(router.API, siteaudit.NewRepository(dependencies.DatabasePool()), keyService, dependencies.RedisClient(), taskcenter.NewSigning(taskRepository, configuration.Edge.MasterKey))
	deploymentstatus.RegisterRoutes(
		router.API,
		deploymentstatus.New(dependencies.DatabasePool(), dependencies.RedisClient(), taskRepository, configuration.Build, time.Now()),
		authService,
		options.WebToken,
	)
	claimService := sitemanagement.NewService(claimRepository, authService, sitemanagement.NewDNSVerifier(net.DefaultResolver), attachmentManager)
	claimService.SetVerificationQueue(taskRepository)
	authService.SetOAuthClaims(claimService)
	if err := sitemanagement.RegisterRoutes(router.API, claimService, options.WebToken, dependencies.RedisClient()); err != nil {
		return nil, err
	}
	return router, nil
}

type claimAttachmentManagerProvider interface {
	ClaimAttachmentManager() *sitemanagement.AttachmentManager
}

func attachmentManagerFromDependencies(dependencies runtimeDependencies) *sitemanagement.AttachmentManager {
	provider, ok := dependencies.(claimAttachmentManagerProvider)
	if !ok {
		return nil
	}
	return provider.ClaimAttachmentManager()
}

func newHTTPServer(processContext context.Context, configuration config.Config, handler http.Handler, logger *slog.Logger) *http.Server {
	requestBaseContext := context.WithoutCancel(processContext)
	return &http.Server{
		Addr:              configuration.ListenAddress(),
		Handler:           handler,
		ReadHeaderTimeout: configuration.HTTP.ReadHeaderTimeout,
		ReadTimeout:       configuration.HTTP.ReadTimeout,
		WriteTimeout:      configuration.HTTP.WriteTimeout,
		IdleTimeout:       configuration.HTTP.IdleTimeout,
		MaxHeaderBytes:    configuration.HTTP.MaxHeaderBytes,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
		BaseContext: func(net.Listener) context.Context {
			return requestBaseContext
		},
	}
}
