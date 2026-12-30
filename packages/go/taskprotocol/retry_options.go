package taskprotocol

import "heyblog.local/taskprotocol/retry"

// The numeric pointers distinguish an intentional zero delay from a missing
// value in a pre-policy request profile or run snapshot.
type RetryOptions struct {
	RetryStrategy    string `json:"retry_strategy,omitempty" enum:"fixed,exponential"`
	RetryBaseDelayMS *int   `json:"retry_base_delay_ms,omitempty" minimum:"0" maximum:"60000"`
	RetryMaxDelayMS  *int   `json:"retry_max_delay_ms,omitempty" minimum:"0" maximum:"60000"`
	BackoffFactor    *int   `json:"backoff_factor,omitempty" minimum:"1" maximum:"5"`
	JitterRatio      *int   `json:"jitter_ratio,omitempty" minimum:"0" maximum:"50"`
}

func (opts RetryOptions) RetryPolicy() retry.Policy {
	p := retry.Default()
	if opts.RetryStrategy != "" {
		p.Strategy = opts.RetryStrategy
	}
	if opts.RetryBaseDelayMS != nil {
		p.BaseDelayMS = *opts.RetryBaseDelayMS
	}
	if opts.RetryMaxDelayMS != nil {
		p.MaxDelayMS = *opts.RetryMaxDelayMS
	}
	if opts.BackoffFactor != nil {
		p.BackoffFactor = *opts.BackoffFactor
	}
	if opts.JitterRatio != nil {
		p.JitterRatio = *opts.JitterRatio
	}
	return p
}
