package databasebackup

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/platform/config"
	"heyblog-api/internal/platform/httpapi"
)

type routeAuth struct {
	user auth.User
	err  error
}

type slowRouteOperation struct{ routeOperation }

func (operation *slowRouteOperation) Inspect(ctx context.Context, file *os.File, actor string) (Inspection, error) {
	select {
	case <-time.After(200 * time.Millisecond):
		return operation.routeOperation.Inspect(ctx, file, actor)
	case <-ctx.Done():
		return Inspection{}, ctx.Err()
	}
}
func TestBackupInspectionOutlivesServerWriteTimeout(t *testing.T) {
	t.Parallel()
	operation := &slowRouteOperation{}
	server := httptest.NewUnstartedServer(backupRouter(t, operation, routeAuth{user: auth.User{ID: "actor", Role: auth.RoleSysAdmin, Active: true}}))
	server.Config.WriteTimeout = 50 * time.Millisecond
	server.Start()
	defer server.Close()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+Path+"/inspect", strings.NewReader(`{"upload_id":"00000000-0000-4000-8000-000000000001"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(httpapi.WebTokenHeader, "backup-test-web-token")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("inspection status=%d", response.StatusCode)
	}
}

func (authenticator routeAuth) Current(context.Context, *http.Request) (auth.User, error) {
	return authenticator.user, authenticator.err
}

type routeOperation struct {
	calls         int
	filePath      string
	initializeErr error
	committed     *RestoreJob
}

func (operation *routeOperation) CommittedJob(_ context.Context, actor string) (*RestoreJob, error) {
	if actor == "actor" {
		return operation.committed, nil
	}
	return nil, nil
}
func (operation *routeOperation) InitializeTasks(context.Context, string, string) error {
	operation.calls++
	return operation.initializeErr
}
func (operation *routeOperation) Export(context.Context) (*os.File, error) {
	operation.calls++
	file, err := os.CreateTemp("", "backup-route-test-*")
	if err != nil {
		return nil, err
	}
	operation.filePath = file.Name()
	if _, err = file.WriteString(`{"format":"synthetic"}`); err != nil {
		return nil, errorsWithCleanup(err, file)
	}
	_, err = file.Seek(0, io.SeekStart)
	return file, err
}
func (operation *routeOperation) Inspect(_ context.Context, file *os.File, actor string) (Inspection, error) {
	operation.calls++
	operation.filePath = file.Name()
	return Inspection{SHA256: fixtureChecksum, CanRestore: true, SourceAdmins: []SourceAdmin{{ID: "00000000-0000-4000-8000-000000000002"}}, RetainedSystemAdminID: actor, Issues: []Issue{}, Datasets: []Dataset{}}, nil
}
func (operation *routeOperation) RestoreWithProgress(_ context.Context, file *os.File, actor, checksum, _ string, _ RestoreJob, _ func(RestoreProgress) error) (Restoration, error) {
	operation.calls++
	operation.filePath = file.Name()
	return Restoration{Status: "restored", SHA256: checksum, AdminMapping: AdminMapping{TargetID: actor}}, nil
}

func backupRouter(t *testing.T, operation Operations, authenticator Authenticator, staged ...*Uploads) *httpapi.Router {
	t.Helper()
	router, err := httpapi.NewRouter(httpapi.Options{Mode: config.ModeDevelopment, HTTP: config.HTTPConfig{MaxBodyBytes: 1024, TrustedProxies: []string{}}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), WebToken: "backup-test-web-token", HealthcheckToken: "health-test-token", BodyLimitOverrides: BodyLimitOverrides()})
	if err != nil {
		t.Fatal(err)
	}
	jobs := NewJobs(operation, nil)
	var uploads *Uploads
	if len(staged) > 0 {
		uploads = staged[0]
	} else {
		uploads = fixtureUploads(t)
	}
	t.Cleanup(jobs.Close)
	RegisterRoutes(router.API, operation, jobs, authenticator, "backup-test-web-token", nil, uploads)
	return router
}

func TestBackupRoutesRequireBothWebAndActiveAdministrator(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, token string
		user        auth.User
		err         error
		status      int
	}{
		{"missing web token", "", auth.User{Role: auth.RoleSysAdmin, Active: true}, nil, 401},
		{"missing session", "backup-test-web-token", auth.User{}, &auth.AuthError{StatusCode: 401}, 401},
		{"session storage unavailable", "backup-test-web-token", auth.User{}, context.DeadlineExceeded, 503},
		{"profile confirmation required", "backup-test-web-token", auth.User{}, &auth.AuthError{StatusCode: 403, Code: "profile_confirmation_required"}, 403},
		{"delegated admin", "backup-test-web-token", auth.User{Role: auth.RoleAdmin, Active: true}, nil, 403},
		{"inactive admin", "backup-test-web-token", auth.User{Role: auth.RoleSysAdmin}, nil, 403},
	} {
		t.Run(test.name, func(t *testing.T) {
			operation := &routeOperation{}
			router := backupRouter(t, operation, routeAuth{user: test.user, err: test.err})
			for _, endpoint := range []struct{ method, path string }{
				{http.MethodPost, "export"}, {http.MethodPost, "inspect"}, {http.MethodPost, "restore"}, {http.MethodPost, "initialize-tasks"},
				{http.MethodGet, "restore-jobs/current"}, {http.MethodGet, "restore-jobs/00000000-0000-4000-8000-000000000000"},
				{http.MethodPost, "restore-jobs/00000000-0000-4000-8000-000000000000/cancel"},
				{http.MethodPost, "uploads"}, {http.MethodGet, "uploads/current"},
				{http.MethodGet, "uploads/00000000-0000-4000-8000-000000000000"},
				{http.MethodPost, "uploads/00000000-0000-4000-8000-000000000000/parts/1"},
				{http.MethodPut, "uploads/00000000-0000-4000-8000-000000000000/parts/1"},
				{http.MethodPost, "uploads/00000000-0000-4000-8000-000000000000/complete"},
				{http.MethodDelete, "uploads/00000000-0000-4000-8000-000000000000"},
			} {
				request := httptest.NewRequest(endpoint.method, Path+"/"+endpoint.path, strings.NewReader("invalid"))
				request.Header.Set(httpapi.WebTokenHeader, test.token)
				response := httptest.NewRecorder()
				router.ServeHTTP(response, request)
				if response.Code != test.status || operation.calls != 0 {
					t.Fatalf("status %d calls %d", response.Code, operation.calls)
				}
			}
		})
	}
}

type interleavedExport struct {
	routeOperation
	duringExport func()
}

func (op *interleavedExport) Export(ctx context.Context) (*os.File, error) {
	op.duringExport()
	return op.routeOperation.Export(ctx)
}

type downloadRecorder struct {
	*httptest.ResponseRecorder
	onWrite func()
}

func (r downloadRecorder) Write(data []byte) (int, error) {
	r.onWrite()
	return r.ResponseRecorder.Write(data)
}

func TestExportReservesOnlyUntilDownload(t *testing.T) {
	t.Parallel()
	op := &interleavedExport{}
	router := backupRouter(t, op, routeAuth{user: auth.User{ID: "actor", Role: auth.RoleSysAdmin, Active: true}})
	request := func(action, body string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, Path+"/"+action, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(httpapi.WebTokenHeader, "backup-test-web-token")
		return req
	}
	const initBody = `{"restore_job_id":"00000000-0000-4000-8000-000000000001","confirmation":"初始化任务系统"}`
	op.duringExport = func() {
		for action, body := range map[string]string{
			"inspect":          `{"upload_id":"00000000-0000-4000-8000-000000000001"}`,
			"restore":          `{"upload_id":"00000000-0000-4000-8000-000000000001","sha256":"` + fixtureChecksum + `","source_admin_id":"00000000-0000-4000-8000-000000000002","confirmation":"确认覆盖"}`,
			"initialize-tasks": initBody,
		} {
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request(action, body))
			if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "database_backup_busy") {
				t.Fatalf("%s during export: status %d", action, response.Code)
			}
		}
	}
	downloaded := false
	response := downloadRecorder{httptest.NewRecorder(), func() {
		downloaded = true
		init := httptest.NewRecorder()
		router.ServeHTTP(init, request("initialize-tasks", initBody))
		if init.Code != http.StatusOK {
			t.Errorf("initialization during download: status %d", init.Code)
		}
	}}
	router.ServeHTTP(response, request("export", "{}"))
	if !downloaded || response.Code != http.StatusOK || op.calls != 2 {
		t.Fatalf("download %v, status %d, calls %d", downloaded, response.Code, op.calls)
	}
}

func TestBackupRoutesReuseStagedFileForInspectionAndRestore(t *testing.T) {
	t.Parallel()
	operation := &routeOperation{}
	router := backupRouter(t, operation, routeAuth{user: auth.User{ID: "actor", Role: auth.RoleSysAdmin, Active: true}})
	for _, action := range []string{"export", "inspect", "restore"} {
		body := `{"upload_id":"00000000-0000-4000-8000-000000000001","sha256":"` + fixtureChecksum + `","source_admin_id":"00000000-0000-4000-8000-000000000002","confirmation":"确认覆盖"}`
		if action == "export" {
			body = `{}`
		}
		if action == "inspect" {
			body = `{"upload_id":"00000000-0000-4000-8000-000000000001"}`
		}
		request := httptest.NewRequest(http.MethodPost, Path+"/"+action, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set(httpapi.WebTokenHeader, "backup-test-web-token")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		want := http.StatusOK
		if action == "restore" {
			want = http.StatusAccepted
		}
		if response.Code != want {
			t.Fatalf("%s status=%d body=%s", action, response.Code, response.Body.String())
		}
		if response.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("missing no-store")
		}
		if action == "inspect" {
			if _, err := os.Stat(operation.filePath); err != nil {
				t.Fatalf("staged file removed by inspect: %v", err)
			}
		}
		if action == "restore" {
			var accepted RestoreJob
			if err := json.Unmarshal(response.Body.Bytes(), &accepted); err != nil {
				t.Fatal(err)
			}
			if accepted.UploadID != "00000000-0000-4000-8000-000000000001" {
				t.Fatal("missing upload association")
			}
			deadline := time.NewTimer(time.Second)
			defer deadline.Stop()
			for {
				request := httptest.NewRequest(http.MethodGet, Path+"/restore-jobs/"+accepted.ID, nil)
				request.Header.Set(httpapi.WebTokenHeader, "backup-test-web-token")
				status := httptest.NewRecorder()
				router.ServeHTTP(status, request)
				var job RestoreJob
				if err := json.Unmarshal(status.Body.Bytes(), &job); err != nil {
					t.Fatal(err)
				}
				if job.Status == "succeeded" {
					break
				}
				select {
				case <-deadline.C:
					t.Fatal("restore did not complete")
				case <-time.After(time.Millisecond):
				}
			}
		}
		if action != "inspect" {
			if _, err := os.Stat(operation.filePath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("temporary retained: %v", err)
			}
		}
	}
}

func TestDestructiveBackupActionsRequireSeparateConfirmations(t *testing.T) {
	t.Parallel()
	operation := &routeOperation{}
	router := backupRouter(t, operation, routeAuth{user: auth.User{ID: "actor", Role: auth.RoleSysAdmin, Active: true}})
	restore := `{"upload_id":"00000000-0000-4000-8000-000000000001","sha256":"` + fixtureChecksum + `","source_admin_id":"00000000-0000-4000-8000-000000000002"`
	for _, test := range []struct {
		action, body string
		status       int
	}{
		{"restore", restore + `}`, 422},
		{"restore", restore + `,"confirmation":"确认覆盖 "}`, 422},
		{"initialize-tasks", `{"confirmation":"初始化任务系统"}`, 422},
		{"initialize-tasks", `{"restore_job_id":"00000000-0000-4000-8000-000000000000","confirmation":"确认覆盖"}`, 422},
		{"initialize-tasks", `{"restore_job_id":"00000000-0000-4000-8000-000000000000","confirmation":"初始化任务系统"}`, 200},
	} {
		request := httptest.NewRequest(http.MethodPost, Path+"/"+test.action, strings.NewReader(test.body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set(httpapi.WebTokenHeader, "backup-test-web-token")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != test.status {
			t.Fatalf("%s status %d, want %d", test.action, response.Code, test.status)
		}
	}
	if operation.calls != 1 {
		t.Fatalf("destructive operations executed %d times", operation.calls)
	}
}

func TestTaskInitializationFailurePreservesRestoreOutcome(t *testing.T) {
	t.Parallel()
	operation := &routeOperation{initializeErr: &pgconn.PgError{Code: "P0001", Message: "synthetic private detail"}}
	router := backupRouter(t, operation, routeAuth{user: auth.User{ID: "actor", Role: auth.RoleSysAdmin, Active: true}})
	request := httptest.NewRequest(http.MethodPost, Path+"/initialize-tasks", strings.NewReader(`{"restore_job_id":"00000000-0000-4000-8000-000000000000","confirmation":"初始化任务系统"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(httpapi.WebTokenHeader, "backup-test-web-token")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	body := response.Body.String()
	if response.Code != http.StatusConflict || !strings.Contains(body, "database_backup_initialize_failed") || strings.Contains(body, "synthetic private detail") {
		t.Fatalf("unexpected initialization failure response, status %d", response.Code)
	}
}

func TestRestoreStatusAfterLostCommitResponse(t *testing.T) {
	t.Parallel()
	const jobID = "00000000-0000-4000-8000-000000000002"
	uploads := fixtureUploads(t)
	uploads.mu.Lock()
	record := &uploads.entries[fixtureID].record
	record.State, record.JobID, record.ErrorCode = "unknown", jobID, "restore_outcome_unknown"
	record.Job = &RestoreJob{ID: jobID, UploadID: fixtureID, Status: "unknown", ErrorCode: record.ErrorCode}
	uploads.mu.Unlock()
	committed := RestoreJob{ID: jobID, UploadID: fixtureID, Status: "succeeded", Initialization: "pending"}
	operation := &routeOperation{committed: &committed}
	read := func(actor, path string) string {
		t.Helper()
		router := backupRouter(t, operation, routeAuth{user: auth.User{ID: actor, Role: auth.RoleSysAdmin, Active: true}}, uploads)
		request := httptest.NewRequest(http.MethodGet, Path+"/"+path, nil)
		request.Header.Set(httpapi.WebTokenHeader, "backup-test-web-token")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("%s status %d", path, response.Code)
		}
		return response.Body.String()
	}
	for _, path := range []string{"uploads/current", "uploads/" + fixtureID, "restore-jobs/current", "restore-jobs/" + jobID} {
		body := read("actor", path)
		if !strings.Contains(body, "succeeded") || strings.Contains(body, "restore_outcome_unknown") || (strings.HasPrefix(path, "restore-jobs") && !strings.Contains(body, "pending")) {
			t.Fatalf("missing committed result for %s", path)
		}
		committed.ID = fixtureID
		if !strings.Contains(read("actor", path), "unknown") {
			t.Fatalf("different job matched %s", path)
		}
		committed.ID = jobID
		committed.UploadID = jobID
		if !strings.Contains(read("actor", path), "unknown") {
			t.Fatalf("different upload matched %s", path)
		}
		committed.UploadID = fixtureID
	}
	for _, path := range []string{"uploads/current", "restore-jobs/current"} {
		if strings.Contains(read("other", path), jobID) {
			t.Fatal("another administrator saw the restore")
		}
	}
}
