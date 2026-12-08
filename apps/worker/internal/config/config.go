package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"heyblog.local/edgerequest"
)

var ErrConfiguration = errors.New("invalid worker configuration")

type Config struct {
	APIURL    string
	Token     string
	Health    string
	Version   string
	Endpoints map[edgerequest.Provider]edgerequest.Endpoint
}

func Load() (Config, error) { return Parse(os.Getenv) }

func Parse(getenv func(string) string) (Config, error) {
	version := strings.TrimSpace(getenv("HEYBLOG_BUILD_COMMIT"))
	if version == "" {
		version = "unknown"
	}
	c := Config{
		APIURL:    getenv("TASK_WORKER_API_URL"),
		Token:     getenv("API_TASK_WORKER_TOKEN"),
		Health:    "127.0.0.1:10202",
		Version:   version,
		Endpoints: make(map[edgerequest.Provider]edgerequest.Endpoint),
	}
	issues := []error{
		validateURL("TASK_WORKER_API_URL", c.APIURL, true),
		validateToken("API_TASK_WORKER_TOKEN", c.Token),
		validateVersion(c.Version),
	}
	for _, platform := range []edgerequest.Provider{edgerequest.Cloudflare, edgerequest.EdgeOne} {
		prefix := "API_EDGE_" + string(platform)
		endpoint := edgerequest.Endpoint{URL: getenv(prefix + "_URL"), Token: getenv(prefix + "_TOKEN")}
		if endpoint.URL == "" && endpoint.Token == "" {
			continue
		}
		issues = append(issues, validateURL(prefix+"_URL", endpoint.URL, false), validateToken(prefix+"_TOKEN", endpoint.Token))
		c.Endpoints[platform] = endpoint
	}
	if err := errors.Join(issues...); err != nil {
		return Config{}, fmt.Errorf("%w: %w", ErrConfiguration, err)
	}
	c.APIURL = strings.TrimRight(c.APIURL, "/")
	return c, nil
}

func validateVersion(value string) error {
	if len(value) < 1 || len(value) > 120 || strings.ContainsAny(value, " \r\n\t") {
		return fmt.Errorf("HEYBLOG_BUILD_COMMIT must be from 1 to 120 bytes without whitespace")
	}
	return nil
}

func validateURL(name, raw string, origin bool) error {
	if raw == "" {
		return fmt.Errorf("%s is required", name)
	}
	u, err := url.Parse(raw)
	if err == nil && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(raw, "?#") {
		if origin && (u.Scheme == "http" || u.Scheme == "https") && strings.TrimRight(u.EscapedPath(), "/") == "" {
			return nil
		}
		if !origin && u.Scheme == "https" {
			return nil
		}
	}
	if origin {
		return fmt.Errorf("%s must be an HTTP(S) origin without credentials, path, query or fragment", name)
	}
	return fmt.Errorf("%s must be an HTTPS endpoint without credentials, query or fragment", name)
}

func validateToken(name, value string) error {
	switch {
	case value == "":
		return fmt.Errorf("%s is required", name)
	case len(value) < 32:
		return fmt.Errorf("%s must be at least 32 bytes long", name)
	case strings.ContainsAny(value, " \r\n\t"):
		return fmt.Errorf("%s must not contain whitespace", name)
	default:
		return nil
	}
}
