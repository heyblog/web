package config

import (
	"errors"
	"slices"
	"strings"
)

// environment records only variable names and validation rules. Never add input values.
type environment struct {
	getenv getenvFunc
	issues []string
}

func (env *environment) issue(key, rule string) {
	env.issues = append(env.issues, key+" "+rule)
}

func (env *environment) err() error {
	if len(env.issues) == 0 {
		return nil
	}
	slices.Sort(env.issues)
	return errors.New(strings.Join(env.issues, "; "))
}

type environmentField struct{ key, value string }

func (env *environment) credentialPair(first, second string, required bool) (string, string) {
	a := environmentField{first, strings.TrimSpace(env.getenv(first))}
	b := environmentField{second, strings.TrimSpace(env.getenv(second))}
	env.requirePair(a, b, required)
	return a.value, b.value
}

func (env *environment) requirePair(a, b environmentField, required bool) {
	if !required && a.value == "" && b.value == "" {
		return
	}
	if a.value == "" {
		env.issue(a.key, "is required")
	}
	if b.value == "" {
		env.issue(b.key, "is required")
	}
}
