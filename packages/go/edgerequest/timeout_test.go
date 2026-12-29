package edgerequest

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type delayedAuthorization struct{}

func (delayedAuthorization) Authorize(ctx context.Context, _ Provider, _, _ string, headers http.Header) (http.Header, error) {
	timer := time.NewTimer(200 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, &Error{Kind: Cancelled, Cause: ctx.Err()}
	case <-timer.C:
		return headers, nil
	}
}

func TestExecute_when_SchedulingWaitExceedsNetworkTimeout(t *testing.T) {
	// Given dispatch pacing longer than the network timeout at each hop.
	var calls atomic.Int32
	client, _ := wireClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		response := chainResponse("/finish", "https://example.com/finish", 200)
		require.NoError(t, json.NewEncoder(w).Encode(response))
	})
	client.config.Authorizer = delayedAuthorization{}
	request := probe()
	request.Timeout = 100 * time.Millisecond
	// When both hops complete quickly after their authorization wait.
	result, err := client.Execute(t.Context(), request)
	// Then scheduling delay does not turn a healthy target into a timeout.
	require.NoError(t, err)
	require.Equal(t, 200, result.Status)
	require.Equal(t, 2, result.Requests)
	require.EqualValues(t, 1, calls.Load())
}

func TestExecute_when_ParentDeadlineExpiresDuringScheduling(t *testing.T) {
	// Given an overall operation deadline shorter than dispatch pacing.
	client, _ := wireClient(t, func(http.ResponseWriter, *http.Request) { t.Error("cancelled request dispatched") })
	client.config.Authorizer = delayedAuthorization{}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	// When the task or ownership-verification deadline expires.
	result, err := client.Execute(ctx, probe())
	// Then pacing remains bounded by the caller's total deadline.
	var failure *Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, Cancelled, failure.Kind)
	require.Zero(t, result.Requests)
}

func TestExecute_when_RedirectsExhaustCombinedNetworkBudget(t *testing.T) {
	// A slow Edge chain cannot extend the dispatch deadline per hop.
	client, _ := wireClient(t, func(w http.ResponseWriter, r *http.Request) {
		var in wireRequest
		_ = json.NewDecoder(r.Body).Decode(&in)
		<-r.Context().Done()
	})
	request := probe()
	request.Timeout = 100 * time.Millisecond
	result, err := client.Execute(t.Context(), request)
	var failure *Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, Cancelled, failure.Kind)
	require.Equal(t, 1, result.Requests)
}

func TestExecute_when_TransportAllowanceKeepsEdgeBudget(t *testing.T) {
	// Given a caller that budgets transport independently of the Edge timer.
	client, auth := wireClient(t, func(w http.ResponseWriter, r *http.Request) {
		var input wireRequest
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.TimeoutMS != 80 {
			t.Error("unexpected Edge timeout", input.TimeoutMS, err)
		}
		time.Sleep(120 * time.Millisecond)
		_ = json.NewEncoder(w).Encode(wireResponse{Error: "resolver", DNSStage: "read"})
	})
	client.config.TransportAllowance = time.Second
	var got Observation
	client.config.Record = func(_ context.Context, o Observation) error { got = o; return nil }
	request := probe()
	request.Timeout = 80 * time.Millisecond
	// When transport takes longer than the Edge timer, the DNS diagnosis still arrives.
	_, err := client.Execute(t.Context(), request)
	var failure *Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, DNS, failure.Kind)
	require.Equal(t, "resolver", got.Result.Diagnostic)
	require.Equal(t, "read", got.Result.DNSStage)
	require.EqualValues(t, 1, auth.calls.Load())
}
