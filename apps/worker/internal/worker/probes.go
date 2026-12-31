package worker

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"time"

	"heyblog.local/edgerequest"
	"heyblog.local/taskprotocol"
)

type probeSession struct {
	worker   *Worker
	path     string
	report   taskprotocol.ProbeReport
	recorded bool
	endpoint edgerequest.Endpoint
}

func (w *Worker) pollProbe(ctx context.Context) {
	if !w.ready.Load() || w.draining.Load() || ctx.Err() != nil {
		return
	}
	work, err := call[*taskprotocol.ProbeWork](ctx, w, "probes/claim", w.identity())
	if err != nil || work == nil {
		return
	}
	ctx, cancel := context.WithDeadline(ctx, work.Deadline)
	defer cancel()
	session := &probeSession{worker: w, path: "probes/" + work.ID, report: taskprotocol.ProbeReport{
		Fence: taskprotocol.Fence{WorkerInput: w.identity(), Token: work.Token}, Platform: work.Platform}}
	client := w.edgeClient(edgerequest.Config{TransportAllowance: transportAllowance(work.TransportAllowanceSeconds), EndpointResolver: func(p edgerequest.Provider) (edgerequest.Endpoint, bool) {
		if p == edgerequest.Provider(work.Platform) && session.endpoint.URL != "" && session.endpoint.Token != "" {
			return session.endpoint, true
		}
		return edgerequest.Endpoint{}, false
	}, Authorizer: session, Record: session.record})
	_, err = client.Execute(ctx, edgerequest.Request{URL: work.URL, Method: work.Method, Platform: edgerequest.Provider(work.Platform),
		MaxBytes: 1 << 20, StatusOnly: true, Timeout: time.Duration(work.TimeoutSeconds) * time.Second,
		MaxRedirects: work.MaxRedirects, SameOrigin: work.SameOrigin})
	if err != nil && !session.recorded {
		// URL and security checks can reject a hop before a permit is issued.
		session.report.Reason = "interrupted"
		var failure *edgerequest.Error
		if errors.As(err, &failure) {
			switch failure.Kind {
			case edgerequest.DNS, edgerequest.Security, edgerequest.Platform, edgerequest.Cancelled:
				session.report.Reason = string(failure.Kind)
			}
		}
		_, _ = call[struct{}](ctx, w, session.path+"/report", session.report)
	}
}

func (s *probeSession) Authorize(ctx context.Context, platform edgerequest.Provider, method, address string, _ http.Header) (http.Header, error) {
	permit, err := call[taskprotocol.Permit](ctx, s.worker, s.path+"/authorize", taskprotocol.ProbeAuthorization{
		Fence: s.report.Fence, Platform: string(platform), Method: method, URL: address})
	if err != nil {
		return nil, err
	}
	if permit.Reason != "" {
		s.recorded = true
		return nil, errDeferred
	}
	s.report.AttemptID = permit.ID
	s.endpoint = edgerequest.Endpoint{URL: permit.EdgeURL, Token: permit.EdgeToken}
	if permit.ID == "" || !time.Now().Before(permit.ExpiresAt) || !s.worker.ready.Load() || s.worker.draining.Load() {
		return nil, errDeferred
	}
	headers := make(http.Header)
	for key, value := range permit.Headers {
		headers.Set(key, string(value))
	}
	return headers, nil
}

var probeColo = regexp.MustCompile("^[A-Z0-9]{3,6}$")

func (s *probeSession) record(ctx context.Context, o edgerequest.Observation) error {
	if o.Intermediate {
		return nil
	}
	report := s.report
	report.Diagnostics = diagnostics(o)
	report.RetryAfter = o.Result.Headers.Get("Retry-After")
	if o.Attempt != "" {
		report.AttemptID = o.Attempt
	}
	report.Status, report.PlatformStatus = o.Result.Status, o.Result.PlatformStatus
	report.Reason, report.DurationMS = o.Reason, o.Result.Duration.Milliseconds()
	if o.Error == edgerequest.DNS && o.Result.Diagnostic != "" {
		report.Reason = o.Result.Diagnostic
	}
	if o.Error != "" && report.Reason == "" {
		report.Reason = "unknown_delivery"
	}
	if transport := o.Result.Node["transport"]; transport == "mock" || transport == "live" {
		report.Transport = transport
	}
	if colo := o.Result.Node["colo"]; probeColo.MatchString(colo) {
		report.Colo = colo
	}
	if report.Diagnostics.Challenge == "" && o.Error == "" && report.Status >= 300 && report.Status < 400 {
		if location := o.Result.Headers.Get("Location"); len(location) <= 4096 {
			report.Location = location
		}
	}
	_, err := call[struct{}](ctx, s.worker, s.path+"/report", report)
	s.recorded = err != nil || report.Location == ""
	s.report.AttemptID = ""
	return err
}
