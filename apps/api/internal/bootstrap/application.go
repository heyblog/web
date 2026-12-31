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
	newHandler       func(httpapi.Options, runtimeDependencies, config.Config) (*httpapi.Router, error)
	newServer        func(string, http.Handler) managedHTTPServer
}

func Run(ctx context.Context, configuration config.Config, logger *slog.Logger) error {
	return run(ctx, configuration, logger, applicationOperations{
		maintenance: startTaskMaintenance,
		listen:      net.Listen,
		openDependencies: func(ctx context.Context, configuration config.Config) (runtimeDependencies, error) {
			return Open(ctx, configuration, logger)
		},
		newHandler: newApplicationHandler,
		newServer: func(address string, handler http.Handler) managedHTTPServer {
			return newHTTPServer(ctx, configuration, address, handler, logger)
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
	router, err := operations.newHandler(httpapi.Options{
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
	bindings := []struct {
		name, address string
		handler       http.Handler
	}{
		{"auth", configuration.AuthListenAddress(), router.Auth},
		{"web", configuration.WebListenAddress(), router.Web},
		{"external", configuration.ExternalListenAddress(), router.External},
		{"internal", configuration.InternalListenAddress(), router.Internal},
	}
	servers := make([]boundServer, 0, len(bindings))
	for _, binding := range bindings {
		listener, err := operations.listen("tcp", binding.address)
		if err != nil {
			failure := withStage(binding.name+"_listener_bind", err)
			for _, bound := range servers {
				failure = errors.Join(failure, withStage("listener_close", bound.listener.Close()))
			}
			return failure
		}
		servers = append(servers, boundServer{listener, operations.newServer(binding.address, binding.handler)})
	}
	if operations.maintenance != nil {
		stop := operations.maintenance(ctx, dependencies.DatabasePool(), configuration, logger)
		defer stop()
	}
	return serve(ctx, configuration, logger, health, servers)
}

type boundServer struct {
	listener net.Listener
	server   managedHTTPServer
}

func serve(ctx context.Context, configuration config.Config, logger *slog.Logger, health *httpapi.Health, servers []boundServer) error {
	// Once all binds succeed, Serve owns the listeners even on early return.
	results := make(chan error, len(servers))
	for _, s := range servers {
		logger.InfoContext(ctx, "HTTP listener bound", "event", "listener_bound", "address", s.listener.Addr().String())
		go func() {
			err := s.server.Serve(s.listener)
			if errors.Is(err, http.ErrServerClosed) {
				err = nil
			}
			results <- withStage("http_serve", err)
		}()
	}
	logger.InfoContext(ctx, "API server started", "event", "server_started",
		"auth_address", configuration.AuthListenAddress(),
		"web_address", configuration.WebListenAddress(),
		"external_address", configuration.ExternalListenAddress(),
		"internal_address", configuration.InternalListenAddress())

	remaining := len(servers)
	var result error
	select {
	case result = <-results:
		remaining--
		health.BeginDrain()
	case <-ctx.Done():
		health.BeginDrain()
		logger.Info("API server draining", "event", "server_draining",
			"drain_delay_ms", configuration.Health.DrainDelay.Milliseconds())
		if configuration.Health.DrainDelay > 0 {
			timer := time.NewTimer(configuration.Health.DrainDelay)
			select {
			case <-timer.C:
			case result = <-results:
				timer.Stop()
				remaining--
			}
		}
	}
	// Drain all listeners concurrently against one shared deadline. Join
	// their Serve calls before releasing any shared runtime dependencies.
	deadline, cancel := context.WithTimeout(context.Background(), configuration.HTTP.ShutdownTimeout)
	defer cancel()
	stopped := make(chan error, len(servers))
	for _, s := range servers {
		go func() {
			err := s.server.Shutdown(deadline)
			if err != nil {
				logger.Error("graceful HTTP shutdown failed", "event", "shutdown_failed",
					"address", s.listener.Addr().String(), "error_type", fmt.Sprintf("%T", err))
				err = errors.Join(withStage("http_shutdown", err), withStage("http_force_close", s.server.Close()))
			}
			stopped <- err
		}()
	}
	for range servers {
		result = errors.Join(result, <-stopped)
	}
	for range remaining {
		result = errors.Join(result, <-results)
	}
	logger.Info("API server stopped", "event", "server_stopped")
	return result
}

func newApplicationHandler(options httpapi.Options, dependencies runtimeDependencies, configuration config.Config) (*httpapi.Router, error) {
	options.BodyLimitOverrides = databasebackup.BodyLimitOverrides()
	options.BodyLimitOverrides[httpapi.Route{Method: "POST", Path: "/api/internal/v1/tasks/targets/:id/report"}] = 2 << 20
	router, err := httpapi.NewRouter(options)
	if err != nil {
		return nil, err
	}
	publicview.RegisterRoutes(router.API, options.WebToken, dependencies.PublicViews())
	keyService := apikey.NewService(apikey.NewRepository(dependencies.DatabasePool()), time.Now)
	sitestats.RegisterRoutes(router.API, sitestats.New(dependencies.DatabasePool(), options.Logger), options.WebToken, dependencies.RedisClient())
	exampleapi.RegisterRoutes(router.API, keyService)
	authService := auth.NewService(auth.Dependencies{Pool: dependencies.DatabasePool(), Redis: dependencies.RedisClient(), MailSender: dependencies.Mail(), VerificationMailer: dependencies.Verification(), Config: auth.Config{
		AccessSecret: configuration.Auth.AccessSecret, RefreshSecret: configuration.Auth.RefreshSecret, AccessTTL: configuration.Auth.AccessTTL, RefreshTTL: configuration.Auth.RefreshTTL,
		VerificationTTL: configuration.Auth.VerificationTTL, PasswordResetTTL: configuration.Auth.PasswordResetTTL, WebBaseURL: configuration.Auth.WebBaseURL,
		GithubClientID: configuration.Auth.GithubClientID, GithubClientSecret: configuration.Auth.GithubClientSecret, GithubScope: configuration.Auth.GithubScope,
		BlogsClubClientID: configuration.Auth.BlogsClubClientID, BlogsClubClientSecret: configuration.Auth.BlogsClubClientSecret,
		MailFrom: configuration.Mail.Senders.Verification.Address,
	}})
	if err := auth.RegisterRoutes(router.API, authService, options.WebToken, configuration.AuthWebToken); err != nil {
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

func newHTTPServer(processContext context.Context, configuration config.Config, address string, handler http.Handler, logger *slog.Logger) *http.Server {
	requestBaseContext := context.WithoutCancel(processContext)
	return &http.Server{
		Addr:              address,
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
