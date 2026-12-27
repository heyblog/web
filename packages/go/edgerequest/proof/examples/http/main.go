// Command http demonstrates a single-process public route behind a TLS proxy.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"

	"heyblog.local/edgerequest/proof"
	"heyblog.local/edgerequest/proof/examples"
)

func main() {
	endpoint := flag.String("jwks", "https://api.example.test"+proof.JWKSPath, "trusted Proof JWKS URL")
	host := flag.String("host", "example.test", "public HTTPS host")
	flag.Parse()
	verifier, err := proof.NewVerifier(*endpoint, examples.Memory(4096))
	if err != nil {
		log.Fatal("invalid Proof JWKS URL")
	}
	normal := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprintln(w, "ordinary") })
	monitor := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprintln(w, "monitor") })
	mux := http.NewServeMux()
	mux.Handle("GET /{$}", examples.Middleware(verifier, *host, "monitor", proof.Cloudflare, normal, monitor))
	mux.Handle("/", normal)
	server := http.Server{Addr: "127.0.0.1:8080", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	if err := server.ListenAndServe(); err != nil {
		log.Fatal("example server stopped")
	}
}
