package edgerequest

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Local is injected only by development clients. Trust the loopback leaf
// exclusively on this transport, never in the process or system trust store.
type Local struct {
	Mode      string
	Endpoints map[string]string
	Transport *http.Transport
}

func NewLocal(mode, cf, eo, certificate string) (*Local, error) {
	if mode == "" {
		return nil, nil
	}
	if mode != "mock" && mode != "live" {
		return nil, errors.New("EDGE_DEV_MODE must be mock or live")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(certificate)) {
		return nil, errors.New("EDGE_DEV_CERT must contain a development certificate")
	}
	local := &Local{Mode: mode, Endpoints: map[string]string{}, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
	for platform, port := range map[string]string{"CF": cf, "EO": eo} {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1024 || n > 65535 || strconv.Itoa(n) != port || cf == eo {
			return nil, errors.New("EDGE_DEV_CF_PORT and EDGE_DEV_EO_PORT must be distinct ports from 1024 to 65535")
		}
		local.Endpoints[platform] = "https://127.0.0.1:" + port + "/v1/execute"
	}
	return local, nil
}

var demoHosts = func() []string {
	hosts := make([]string, 36)
	for i := range hosts {
		hosts[i] = fmt.Sprintf("blog-%02d.heyblog.test", i+1)
	}
	return hosts
}()

func DemoHosts() []string { return slices.Clone(demoHosts) }

func (l *Local) Allows(raw string) bool {
	if l == nil {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return slices.Contains(demoHosts, host) || l.Mode == "live" && !strings.HasSuffix(strings.TrimSuffix(host, "."), ".test")
}

func (l *Local) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	if slices.Contains(demoHosts, host) {
		// A synthetic answer for the normal public-address gate. Both local
		// adapters serve these names in memory and never dial this address.
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	}
	if l.Mode != "live" || strings.HasSuffix(strings.TrimSuffix(host, "."), ".test") {
		return nil, errors.New("target outside development fixtures")
	}
	return net.DefaultResolver.LookupNetIP(ctx, network, host)
}
