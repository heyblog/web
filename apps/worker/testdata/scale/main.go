// Runs a real worker for the isolated API scale test. The API address and
// transport are fixed to loopback. No URL in a permit can change that.
package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"

	"heyblog-worker/internal/config"
	"heyblog-worker/internal/worker"
)

type localEdge struct {
	port      string
	transport http.Transport
	interrupt bool
}

func (e *localEdge) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.String() != "https://edge.example.test/v1/execute" {
		return nil, errors.New("unexpected scale test executor")
	}
	local := req.Clone(req.Context())
	local.URL.Scheme = "http"
	local.URL.Host = "127.0.0.1:" + e.port
	response, err := e.transport.RoundTrip(local)
	if err == nil && e.interrupt {
		_ = response.Body.Close()
		// Simulate losing a process after the executor sent a request but
		// before the worker could submit its report.
		os.Exit(0)
	}
	return response, err
}

func testDNS(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New("unexpected worker DNS lookup")
}

func main() {
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: testDNS}
	interrupt := len(os.Args) == 4 && os.Args[3] == "interrupt"
	if len(os.Args) != 3 && !interrupt {
		os.Exit(2)
	}
	for _, arg := range os.Args[1:3] {
		if _, err := strconv.ParseUint(arg, 10, 16); err != nil {
			os.Exit(2)
		}
	}
	http.DefaultTransport = &localEdge{interrupt: interrupt, port: os.Args[2], transport: http.Transport{MaxIdleConnsPerHost: 32}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		cancel()
	}()
	w := worker.New(config.Config{APIURL: "http://127.0.0.1:" + os.Args[1], Token: "worker-token", Version: "scale"}, slog.Default())
	w.Run(ctx)
}
