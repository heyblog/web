package siteaudit

import "testing"

func TestIntentFromOriginalSubmission(t *testing.T) {
	for _, tc := range []struct {
		action Action
		base   string
		want   Intent
	}{
		{ActionUpdate, `{"visibility":"REMOVED","resubmission":true}`, IntentRelist},
		{ActionUpdate, `{"visibility":"VISIBLE","resubmission":true}`, IntentReclassify},
		{ActionUpdate, `{"visibility":"REMOVED"}`, "UPDATE"},
		{ActionRestore, `{"visibility":"REMOVED"}`, "RESTORE"},
		{ActionCreate, "", "CREATE"},
	} {
		base, err := decodeSubmissionBase([]byte(tc.base))
		if err != nil {
			t.Fatal(err)
		}
		if got := submissionIntent(tc.action, base); got != tc.want {
			t.Errorf("%s with %s: got %s, want %s", tc.action, tc.base, got, tc.want)
		}
	}
}
