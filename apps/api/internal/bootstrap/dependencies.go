package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"heyblog-api/internal/features/databasebackup"
	"heyblog-api/internal/features/publicview"
	"heyblog-api/internal/features/sitemanagement"
	"heyblog-api/internal/features/sitestats"
	"heyblog-api/internal/infrastructure/cache"
	"heyblog-api/internal/infrastructure/database"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
	"heyblog-api/internal/infrastructure/mail"
	"heyblog-api/internal/platform/config"
)

type Dependencies struct {
	Database           *pgxpool.Pool
	Redis              *redis.Client
	MailSender         mail.Sender
	VerificationMailer *mail.VerificationMailer
	views              publicview.Reader
	metrics            *sitestats.Service
	backupJobs         *databasebackup.Jobs
	backupUploads      *databasebackup.Uploads
	stopClosureNotices func()
	attachmentWorker   *sitemanagement.AttachmentCleanupWorker
	attachmentManager  *sitemanagement.AttachmentManager

	pingDatabase  func(context.Context) error
	pingRedis     func(context.Context) error
	closeDatabase func()
	closeRedis    func() error
	closeOnce     sync.Once
	closeErr      error
}

type dependencyOperations struct {
	logger        *slog.Logger
	migrate       func(context.Context, string) error
	openDatabase  func(context.Context, config.DatabaseConfig) (*pgxpool.Pool, error)
	closeDatabase func(*pgxpool.Pool)
	openRedis     func(context.Context, config.RedisConfig) (*redis.Client, error)
	closeRedis    func(*redis.Client) error
	openMail      func(context.Context, config.MailConfig) (mail.Sender, error)
}

type ReadinessError struct {
	component string
	cause     error
}

func Open(ctx context.Context, configuration config.Config, logger *slog.Logger) (*Dependencies, error) {
	return open(ctx, configuration, dependencyOperations{
		logger:        logger,
		migrate:       database.Migrate,
		openDatabase:  database.OpenPool,
		closeDatabase: func(pool *pgxpool.Pool) { pool.Close() },
		openRedis:     cache.OpenRedis,
		closeRedis:    func(client *redis.Client) error { return client.Close() },
		openMail:      openMail,
	})
}

func openMail(ctx context.Context, configuration config.MailConfig) (mail.Sender, error) {
	switch configuration.Transport {
	case config.MailTransportSMTP:
		return mail.OpenSMTP(ctx, configuration.SMTP.Address, configuration.SMTP.Timeout)
	case config.MailTransportSES:
		return mail.OpenSES(ctx, configuration.SES.Region)
	default:
		return nil, fmt.Errorf("unsupported mail transport %q", configuration.Transport)
	}
}

func open(ctx context.Context, configuration config.Config, operations dependencyOperations) (*Dependencies, error) {
	if err := operations.migrate(ctx, configuration.MigrationDatabaseURL); err != nil {
		return nil, withStage("database_migration", err)
	}

	pool, err := operations.openDatabase(ctx, configuration.Database)
	if err != nil {
		return nil, withStage("database_open", err)
	}

	redisClient, err := operations.openRedis(ctx, configuration.Redis)
	if err != nil {
		operations.closeDatabase(pool)
		return nil, withStage("redis_open", err)
	}

	mailSender, err := operations.openMail(ctx, configuration.Mail)
	if err != nil {
		closeErr := operations.closeRedis(redisClient)
		operations.closeDatabase(pool)
		return nil, errors.Join(
			withStage("mail_open", err),
			withStage("redis_close", closeErr),
		)
	}

	backupUploads, err := databasebackup.NewUploads(ctx, redisClient, configuration, operations.logger)
	if err != nil {
		closeErr := operations.closeRedis(redisClient)
		operations.closeDatabase(pool)
		return nil, errors.Join(withStage("backup_uploads_open", err), withStage("redis_close", closeErr))
	}
	claimRepository := sitemanagement.NewRepository(pool)
	attachmentManager, err := sitemanagement.NewAttachmentManager(claimRepository, configuration.BackupCOS)
	if err != nil {
		backupUploads.Close()
		closeErr := operations.closeRedis(redisClient)
		operations.closeDatabase(pool)
		return nil, errors.Join(withStage("claim_attachments_open", err), withStage("redis_close", closeErr))
	}
	var stopClosureNotices func()
	var attachmentWorker *sitemanagement.AttachmentCleanupWorker
	if pool != nil {
		stopClosureNotices = startClosureNotices(ctx, dbgen.New(pool), mail.NewSubmissionMailer(mailSender, configuration.Mail.Senders.Submission.Address), operations.logger)
		attachmentWorker = sitemanagement.NewAttachmentCleanupWorker(ctx, claimRepository, attachmentManager.Storage(), operations.logger)
	}
	metrics := sitestats.New(pool, nil)
	return &Dependencies{
		Database:           pool,
		Redis:              redisClient,
		MailSender:         mailSender,
		VerificationMailer: mail.NewVerificationMailer(mailSender, configuration.Mail.Senders.Verification.Address, configuration.Auth.VerificationTTL),
		views:              publicview.New(dbgen.New(pool), metrics),
		metrics:            metrics,
		backupJobs:         databasebackup.NewJobs(databasebackup.New(pool), nil),
		backupUploads:      backupUploads,
		stopClosureNotices: stopClosureNotices,
		attachmentWorker:   attachmentWorker,
		attachmentManager:  attachmentManager,
		pingDatabase: func(ctx context.Context) error {
			return pool.Ping(ctx)
		},
		pingRedis: func(ctx context.Context) error {
			return redisClient.Ping(ctx).Err()
		},
		closeDatabase: func() {
			operations.closeDatabase(pool)
		},
		closeRedis: func() error { return operations.closeRedis(redisClient) },
	}, nil
}

func (dependencies *Dependencies) BackupJobs() *databasebackup.Jobs { return dependencies.backupJobs }
func (dependencies *Dependencies) BackupUploads() *databasebackup.Uploads {
	return dependencies.backupUploads
}

func (dependencies *Dependencies) ClaimAttachmentManager() *sitemanagement.AttachmentManager {
	return dependencies.attachmentManager
}

func (dependencies *Dependencies) PublicViews() publicview.Reader {
	return dependencies.views
}

func (dependencies *Dependencies) Ready(ctx context.Context) error {
	checks := []struct {
		component string
		check     func(context.Context) error
	}{
		{component: "database", check: dependencies.pingDatabase},
		{component: "redis", check: dependencies.pingRedis},
	}
	errorsChannel := make(chan error, len(checks))
	for _, check := range checks {
		go func() {
			if check.check == nil {
				errorsChannel <- &ReadinessError{component: check.component, cause: errors.New("readiness check is not configured")}
				return
			}
			if err := check.check(ctx); err != nil {
				errorsChannel <- &ReadinessError{component: check.component, cause: err}
				return
			}
			errorsChannel <- nil
		}()
	}

	var readinessErrors []error
	for range checks {
		if err := <-errorsChannel; err != nil {
			readinessErrors = append(readinessErrors, err)
		}
	}
	return errors.Join(readinessErrors...)
}

func (dependencies *Dependencies) DatabasePool() *pgxpool.Pool {
	return dependencies.Database
}

func (dependencies *Dependencies) RedisClient() *redis.Client { return dependencies.Redis }

func (dependencies *Dependencies) Mail() mail.Sender { return dependencies.MailSender }

func (dependencies *Dependencies) Verification() *mail.VerificationMailer {
	return dependencies.VerificationMailer
}

func (dependencies *Dependencies) Close() error {
	dependencies.closeOnce.Do(func() {
		if dependencies.backupJobs != nil {
			dependencies.backupJobs.Close()
		}
		if dependencies.backupUploads != nil {
			dependencies.backupUploads.Close()
		}
		if dependencies.stopClosureNotices != nil {
			dependencies.stopClosureNotices()
		}
		if dependencies.attachmentWorker != nil {
			dependencies.attachmentWorker.Close()
		}
		if dependencies.metrics != nil {
			dependencies.metrics.Close()
		}
		var closeErrors []error
		if dependencies.closeRedis != nil {
			if err := dependencies.closeRedis(); err != nil {
				closeErrors = append(closeErrors, fmt.Errorf("close Redis: %w", err))
			}
		}
		if dependencies.closeDatabase != nil {
			dependencies.closeDatabase()
		}
		dependencies.closeErr = errors.Join(closeErrors...)
	})
	return dependencies.closeErr
}

func (err *ReadinessError) Error() string {
	return err.component + " readiness: " + err.cause.Error()
}

func (err *ReadinessError) Unwrap() error {
	return err.cause
}

func (err *ReadinessError) Component() string {
	return err.component
}
