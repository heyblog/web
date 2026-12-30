package taskcenter

import (
	"fmt"
	"strings"
	"time"

	edgeclient "heyblog.local/edgerequest"

	"github.com/google/uuid"
)

func (input ScheduleInput) Validate(now time.Time) (time.Time, error) {
	c := input.Configuration
	if strings.TrimSpace(input.Name) == "" || len(input.Name) > 120 || (input.Kind != "monitor" && input.Kind != "rss") {
		return time.Time{}, fmt.Errorf("invalid schedule name or kind")
	}
	if c.Scope != "all" && c.Scope != "selected" || c.Scope == "selected" && len(c.SiteIDs) == 0 || len(c.SiteIDs) > 10000 {
		return time.Time{}, fmt.Errorf("invalid target scope")
	}
	for _, id := range c.SiteIDs {
		if _, err := uuid.Parse(id); err != nil {
			return time.Time{}, fmt.Errorf("invalid site identifier")
		}
	}
	if c.TimeoutSeconds < 1 || c.TimeoutSeconds > 30 || c.IntervalMS < 0 || c.IntervalMS > 60000 || c.Concurrency < 1 || c.Concurrency > 16 || c.Retries < 0 || c.Retries > 2 || !c.RetryPolicy().Valid() {
		return time.Time{}, fmt.Errorf("request limits are invalid")
	}
	if input.Kind != "monitor" && (c.ForceDual || c.ExcludeSample) {
		return time.Time{}, fmt.Errorf("only monitoring supports node and sampling options")
	}
	if _, err := edgeclient.ConfiguredHeaders(c.Headers); err != nil {
		return time.Time{}, err
	}
	return c.Next(now)
}
