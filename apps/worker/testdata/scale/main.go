// Runs a real worker for the isolated API scale test. The API address and
// transport are fixed to loopback. No URL in a permit can change that.
package main

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"

	"heyblog-worker/internal/config"
	"heyblog-worker/internal/worker"

	"golang.org/x/net/dns/dnsmessage"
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

// net.Pipe uses DNS stream framing. Provide a public test answer in memory
// so the worker can apply its usual destination checks without external DNS.
func testDNS(context.Context, string, string) (net.Conn, error) {
	client, server := net.Pipe()
	go func() {
		defer func() { _ = server.Close() }()
		var n uint16
		if binary.Read(server, binary.BigEndian, &n) != nil {
			return
		}
		buf := make([]byte, n)
		var msg dnsmessage.Message
		if _, err := io.ReadFull(server, buf); err != nil || msg.Unpack(buf) != nil || len(msg.Questions) != 1 {
			return
		}
		msg.Response = true
		msg.RecursionAvailable = true
		q := msg.Questions[0]
		if q.Type == dnsmessage.TypeA {
			msg.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class, Type: q.Type}, Body: &dnsmessage.AResource{A: [4]byte{93, 184, 216, 34}}}}
		}
		b, err := msg.Pack()
		if err == nil {
			_, _ = server.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...))
		}
	}()
	return client, nil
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
