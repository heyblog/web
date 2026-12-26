package config

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// EdgeConfig separates service authentication from target request signing.
type EdgeConfig struct {
	WorkerToken string
	MasterKey   []byte
}

func (env *environment) edgeConfig() EdgeConfig {
	c := EdgeConfig{WorkerToken: env.getenv("API_TASK_WORKER_TOKEN")}
	env.checkServiceToken(environmentField{"API_TASK_WORKER_TOKEN", c.WorkerToken})
	raw := env.getenv("API_REQUEST_SIGNING_MASTER_KEY")
	if raw != "" {
		key, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || len(key) != 32 {
			env.issue("API_REQUEST_SIGNING_MASTER_KEY", "must encode exactly 32 bytes in base64")
		} else {
			c.MasterKey = key
		}
	}
	return c
}

func (env *environment) checkServiceToken(field environmentField) {
	switch {
	case field.value == "":
	case strings.ContainsAny(field.value, " \r\n\t"):
		env.issue(field.key, "must not contain whitespace")
	case len(field.value) < 32:
		env.issue(field.key, "must contain at least 32 bytes")
	}
}

type WorkerConfig struct {
	APIURL string
	Token  string
}

func LoadWorker() (WorkerConfig, error) { return resolveWorker(os.Getenv) }
func resolveWorker(getenv getenvFunc) (WorkerConfig, error) {
	c := WorkerConfig{APIURL: strings.TrimRight(getenv("TASK_WORKER_API_URL"), "/"), Token: getenv("API_TASK_WORKER_TOKEN")}
	parsed, err := url.Parse(c.APIURL)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return c, fmt.Errorf("TASK_WORKER_API_URL must be an HTTP(S) API origin")
	}
	if parsed.Path != "" || len(c.Token) < 32 || strings.ContainsAny(c.Token, " \r\n\t") {
		return c, fmt.Errorf("worker API origin or token is invalid")
	}
	return c, nil
}
