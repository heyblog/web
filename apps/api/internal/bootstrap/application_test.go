package bootstrap

import (
	"context"
	"errors"
	"heyblog-api/internal/features/databasebackup"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"heyblog-api/internal/features/publicview"
	"heyblog-api/internal/infrastructure/mail"
	"heyblog-api/internal/platform/config"
	"heyblog-api/internal/platform/httpapi"
)

func TestRunClosesDependenciesWhenListenFails(t *testing.T) {
	t.Parallel()

	wantErr := errors.New("address in use")
	var closeCount atomic.Int32
	err := run(context.Background(), applicationTestConfig(), discardLogger(), applicationOperations{
		listen: func(string, string) (net.Listener, error) { return nil, wantErr },
		openDependencies: func(context.Context, config.Config) (runtimeDependencies, error) {
			return &stubRuntimeDependencies{close: func() error {
				closeCount.Add(1)
				return nil
			}}, nil
		},
		newHandler: func(httpapi.Options, runtimeDependencies, config.Config) (*httpapi.Router, error) {
			return &httpapi.Router{}, nil
		},
		newServer: func(string, http.Handler) managedHTTPServer { return &stubHTTPServer{} },
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("run() error = %v, want listen error", err)
	}
	if closeCount.Load() != 1 {
		t.Fatalf("dependency close count = %d, want 1", closeCount.Load())
	}
}

func TestRunDoesNotListenWhenDependenciesFail(t *testing.T) {
	t.Parallel()

	listenCalled := false
	wantErr := errors.New("migration failed")
	err := run(context.Background(), applicationTestConfig(), discardLogger(), applicationOperations{
		listen: func(string, string) (net.Listener, error) {
			listenCalled = true
			return &stubListener{}, nil
		},
		openDependencies: func(context.Context, config.Config) (runtimeDependencies, error) {
			return nil, wantErr
		},
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("run() error = %v, want dependency error", err)
	}
	if listenCalled {
		t.Fatal("listener opened before dependencies were ready")
	}
}

func TestRunForcesServerCloseBeforeDependenciesOnShutdownFailure(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	shutdownErr := errors.New("shutdown deadline")
	var sequence atomic.Int32
	var shutdownOrder atomic.Int32
	var forceCloseOrder atomic.Int32
	var dependencyCloseOrder atomic.Int32
	server := &stubHTTPServer{
		serveDone: make(chan struct{}),
		shutdown: func(context.Context) error {
			shutdownOrder.Store(sequence.Add(1))
			return shutdownErr
		},
		close: func() error {
			forceCloseOrder.Store(sequence.Add(1))
			return nil
		},
	}
	dependencies := &stubRuntimeDependencies{close: func() error {
		dependencyCloseOrder.Store(sequence.Add(1))
		return nil
	}}
	var health *httpapi.Health
	var healthcheckToken string
	var webToken string
	wantPool := &pgxpool.Pool{}
	wantViews := publicview.New(nil, nil)
	dependencies.pool = wantPool
	dependencies.views = wantViews
	err := run(ctx, applicationTestConfig(), discardLogger(), applicationOperations{
		listen:           func(string, string) (net.Listener, error) { return &stubListener{}, nil },
		openDependencies: func(context.Context, config.Config) (runtimeDependencies, error) { return dependencies, nil },
		newHandler: func(options httpapi.Options, runtime runtimeDependencies, _ config.Config) (*httpapi.Router, error) {
			health = options.Health
			healthcheckToken = options.HealthcheckToken
			webToken = options.WebToken

			if runtime.DatabasePool() != wantPool {
				t.Fatalf("database pool = %p, want %p", runtime.DatabasePool(), wantPool)
			}
			return &httpapi.Router{}, nil
		},
		newServer: func(address string, _ http.Handler) managedHTTPServer {
			if address == applicationTestConfig().ExternalListenAddress() {
				return server
			}
			done := make(chan struct{})
			return &stubHTTPServer{serveDone: done, shutdown: func(context.Context) error {
				close(done)
				return nil
			}}
		},
	})

	if !errors.Is(err, shutdownErr) {
		t.Fatalf("run() error = %v, want shutdown error", err)
	}
	if shutdownOrder.Load() == 0 || forceCloseOrder.Load() <= shutdownOrder.Load() || dependencyCloseOrder.Load() <= forceCloseOrder.Load() {
		t.Fatalf("orders = shutdown:%d force:%d dependencies:%d, want strict shutdown order", shutdownOrder.Load(), forceCloseOrder.Load(), dependencyCloseOrder.Load())
	}
	if health == nil || health.Ready(context.Background()) == nil {
		t.Fatal("health was not marked draining before shutdown")
	}
	if healthcheckToken != applicationTestConfig().HealthcheckToken {
		t.Fatalf("healthcheck token = %q, want configured token", healthcheckToken)
	}
	if webToken != applicationTestConfig().WebToken {
		t.Fatalf("web token = %q, want configured token", webToken)
	}
}

func TestHTTPServerBaseContextOutlivesProcessCancellation(t *testing.T) {
	t.Parallel()

	processContext, cancel := context.WithCancel(context.Background())
	server := newHTTPServer(processContext, applicationTestConfig(), "127.0.0.1:10201", http.NewServeMux(), discardLogger())
	requestBase := server.BaseContext(&stubListener{})
	cancel()

	select {
	case <-requestBase.Done():
		t.Fatal("request base context was canceled by the process signal")
	default:
	}
}

func applicationTestConfig() config.Config {
	return config.Config{
		Mode:             config.ModeDevelopment,
		HealthcheckToken: "test-healthcheck-token-0123456789abcdef",
		WebToken:         "test-web-service-token-0123456789abcdef",
		AuthWebToken:     strings.Repeat("a", 32),
		Server:           config.ServerConfig{Host: "127.0.0.1", AuthPort: 10006, WebPort: 10106, ExternalPort: 10201, InternalPort: 10206},
		HTTP: config.HTTPConfig{
			ReadHeaderTimeout: time.Second,
			ReadTimeout:       time.Second,
			WriteTimeout:      time.Second,
			IdleTimeout:       time.Second,
			ShutdownTimeout:   time.Millisecond,
			MaxHeaderBytes:    1024,
			MaxBodyBytes:      1024,
		},
		Health: config.HealthConfig{ReadinessTimeout: time.Second, DrainDelay: time.Millisecond},
	}
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

type stubListener struct {
	closeCount atomic.Int32
}

func (listener *stubListener) Accept() (net.Conn, error) { return nil, errors.New("not implemented") }
func (listener *stubListener) Close() error {
	listener.closeCount.Add(1)
	return nil
}
func (listener *stubListener) Addr() net.Addr { return stubAddress("test") }

type stubAddress string

func (address stubAddress) Network() string { return string(address) }
func (address stubAddress) String() string  { return string(address) }

type stubRuntimeDependencies struct {
	cache *redis.Client
	close func() error
	pool  *pgxpool.Pool
	views publicview.Reader
}

func (*stubRuntimeDependencies) Ready(context.Context) error { return nil }
func (dependencies *stubRuntimeDependencies) PublicViews() publicview.Reader {
	return dependencies.views
}
func (dependencies *stubRuntimeDependencies) Close() error                { return dependencies.close() }
func (dependencies *stubRuntimeDependencies) DatabasePool() *pgxpool.Pool { return dependencies.pool }
func (dependencies *stubRuntimeDependencies) RedisClient() *redis.Client  { return dependencies.cache }
func (*stubRuntimeDependencies) Mail() mail.Sender                        { return nil }
func (*stubRuntimeDependencies) Verification() *mail.VerificationMailer   { return nil }

type stubHTTPServer struct {
	serveDone chan struct{}
	shutdown  func(context.Context) error
	close     func() error
}

func (server *stubHTTPServer) Serve(net.Listener) error {
	<-server.serveDone
	return http.ErrServerClosed
}
func (server *stubHTTPServer) Shutdown(ctx context.Context) error { return server.shutdown(ctx) }
func (server *stubHTTPServer) Close() error {
	select {
	case <-server.serveDone:
	default:
		close(server.serveDone)
	}
	return server.close()
}

func (dependencies *stubRuntimeDependencies) BackupJobs() *databasebackup.Jobs {
	return databasebackup.NewJobs(nil, nil)
}

func (dependencies *stubRuntimeDependencies) BackupUploads() *databasebackup.Uploads { return nil }

func TestRunClosesAllListenersWhenLastPortIsBusy(t *testing.T) {
	t.Parallel()
	cfg := applicationTestConfig()
	opened := map[string]*stubListener{}
	busy := errors.New("internal port busy")
	err := run(t.Context(), cfg, discardLogger(), applicationOperations{
		openDependencies: func(context.Context, config.Config) (runtimeDependencies, error) {
			return &stubRuntimeDependencies{close: func() error { return nil }}, nil
		},
		newHandler: func(httpapi.Options, runtimeDependencies, config.Config) (*httpapi.Router, error) {
			return &httpapi.Router{}, nil
		},
		listen: func(_, addr string) (net.Listener, error) {
			if addr == cfg.InternalListenAddress() {
				return nil, busy
			}
			opened[addr] = &stubListener{}
			return opened[addr], nil
		},
		newServer: func(string, http.Handler) managedHTTPServer { return &stubHTTPServer{} },
	})
	if !errors.Is(err, busy) {
		t.Fatalf("run error = %v", err)
	}
	for _, addr := range []string{cfg.AuthListenAddress(), cfg.WebListenAddress(), cfg.ExternalListenAddress()} {
		if opened[addr] == nil || opened[addr].closeCount.Load() != 1 {
			t.Fatalf("listener %s should have opened and closed once", addr)
		}
	}
}

func TestListenerFailureStopsBothServers(t *testing.T) {
	t.Parallel()
	cfg := applicationTestConfig()
	cfg.HTTP.ShutdownTimeout = time.Second
	health := httpapi.NewHealth(&stubRuntimeDependencies{}, time.Second)
	done := make(chan struct{})
	var closed atomic.Int32
	servers := []boundServer{
		{&stubListener{}, newHTTPServer(t.Context(), cfg, cfg.ExternalListenAddress(), http.NewServeMux(), discardLogger())},
		{&stubListener{}, &stubHTTPServer{serveDone: done, shutdown: func(context.Context) error {
			closed.Add(1)
			close(done)
			return nil
		}}},
	}
	err := serve(t.Context(), cfg, discardLogger(), health, servers)
	if err == nil || closed.Load() != 1 || health.Ready(t.Context()) == nil {
		t.Fatalf("serve error = %v, peer shutdowns = %d, want failure and drain", err, closed.Load())
	}
}
