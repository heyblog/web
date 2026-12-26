package databasebackup

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestAccountBackupConversionUsesOAuthBindings(t *testing.T) {
	doc := document{header: Header{SchemaVersion: 3}, legacyOAuth: map[string]bool{"oauth-user": true}}
	for _, test := range []struct{ id, state string }{{"oauth-user", "PENDING"}, {"local-user", "NOT_REQUIRED"}} {
		raw, err := doc.convertRow("identity.users", json.RawMessage(`{"id":"`+test.id+`","username":"retained"}`))
		if err != nil {
			t.Fatal(err)
		}
		var row struct {
			Username string `json:"username"`
			State    string `json:"profile_confirmation_status"`
			Used     int    `json:"username_changes_used"`
		}
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		if row.State != test.state || row.Used != 0 || row.Username != "retained" {
			t.Fatalf("converted account: %+v", row)
		}
	}
	current := document{header: Header{SchemaVersion: 4}}
	original := json.RawMessage(`{"id":"oauth-user","profile_confirmation_status":"CONFIRMED","username_changes_used":1}`)
	raw, err := current.convertRow("identity.users", original)
	if err != nil || string(raw) != string(original) {
		t.Fatalf("current state changed: %s / %v", raw, err)
	}
}

func TestLegacyClaimConversionPreservesOriginalShortEvidence(t *testing.T) {
	for _, version := range []int{3, 4, 5} {
		doc := document{header: Header{SchemaVersion: version}}
		raw, err := doc.convertRow("directory.site_claims", json.RawMessage(`{"evidence":"Historical proof"}`))
		if err != nil {
			t.Fatal(err)
		}
		var row map[string]json.RawMessage
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		if string(row["evidence"]) != `"Historical proof"` || string(row["reviewed_at"]) != "null" {
			t.Fatalf("legacy claim changed: %s", raw)
		}
		if _, err := doc.convertRow("directory.site_claims", json.RawMessage(`{"reviewed_at":null}`)); err == nil {
			t.Fatal("legacy row accepted new field")
		}
	}
}

func TestRestoredEvidenceNeverRetainsSourceObjectAuthority(t *testing.T) {
	doc := document{header: Header{SchemaVersion: 6}}
	for _, status := range []string{"UPLOADING", "READY", "BOUND", "CLEANUP_PENDING", "ARCHIVED"} {
		raw, err := doc.convertRow("directory.site_claim_attachments", json.RawMessage(`{"filename":"proof.pdf","status":"`+status+`","storage_key":"backup/foreign","storage_identity":"source","cleanup_requested_at":null,"archive_at":"2024-01-01T00:00:00Z","purge_at":"2024-02-01T00:00:00Z"}`))
		if err != nil {
			t.Fatal(err)
		}
		var row map[string]json.RawMessage
		_ = json.Unmarshal(raw, &row)
		if string(row["status"]) != `"DELETED"` || string(row["storage_key"]) != `""` || string(row["storage_identity"]) != `""` || string(row["filename"]) != `"proof.pdf"` {
			t.Fatalf("source authority retained: %s", raw)
		}
	}
}

func TestRestoredEvidenceRejectsMalformedSourceBeforeClearing(t *testing.T) {
	valid := map[string]json.RawMessage{
		"status": json.RawMessage(`"READY"`), "storage_key": json.RawMessage(`"proof"`),
		"storage_identity": json.RawMessage(`"source"`), "cleanup_requested_at": json.RawMessage(`null`),
		"archive_at": json.RawMessage(`null`), "purge_at": json.RawMessage(`null`),
	}
	doc := document{header: Header{SchemaVersion: 6}}
	for _, tc := range []struct{ field, value string }{
		{"status", `"INVALID"`}, {"storage_key", `null`}, {"storage_identity", `{}`},
		{"cleanup_requested_at", `"invalid"`}, {"archive_at", `1`}, {"purge_at", `false`},
	} {
		t.Run(tc.field, func(t *testing.T) {
			previous := valid[tc.field]
			valid[tc.field] = json.RawMessage(tc.value)
			raw, err := json.Marshal(valid)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := doc.convertRow("directory.site_claim_attachments", raw); err == nil {
				t.Fatal("malformed attachment field was cleared without validation")
			}
			valid[tc.field] = previous
		})
	}
}

func TestLegacySiteConversionRejectsExplicitClassification(t *testing.T) {
	doc := document{header: Header{SchemaVersion: 6}}
	_, err := doc.convertRow("directory.sites", json.RawMessage(`{"access_scope":"ALL","blog_status":"NON_BLOG"}`))
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("legacy site accepted a classification: %v", err)
	}
}

func TestLegacyInvalidURLConversionRejectsMalformedSource(t *testing.T) {
	doc := document{header: Header{SchemaVersion: 13}}
	for _, fields := range []string{
		`"url_invalid":true,"blog_status":"URL_INVALID"`,
		`"url_invalid":true,"blog_status":"UNKNOWN"`,
		`"url_invalid":null,"blog_status":"BLOG"`,
		`"url_invalid":"true","blog_status":"BLOG"`,
	} {
		row := json.RawMessage(`{"access_scope":null,"status":null,"last_checked_at":null,"basic_annotated":false,"friends_annotated":false,` + fields + `}`)
		if _, err := doc.convertRow("directory.sites", row); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid legacy classification %s: %v", fields, err)
		}
	}
}

func TestEmailChangeClaimBackupConversion(t *testing.T) {
	legacy, err := convertSiteClaim(7, json.RawMessage(`{"status":"PENDING","reviewed_at":null}`))
	if err != nil || string(legacy) != `{"email_change_id":null,"email_change_ownership_id":null,"reviewed_at":null,"status":"PENDING"}` {
		t.Fatalf("schema 7 claim: %s / %v", legacy, err)
	}
	pending := json.RawMessage(`{"email_change_id":"request","email_change_ownership_id":"owner","status":"PENDING","created_at":"2026-11-01T00:00:00Z","reviewed_at":null}`)
	closed, err := convertSiteClaim(8, pending)
	if err != nil || string(closed) != `{"created_at":"2026-11-01T00:00:00Z","email_change_id":"request","email_change_ownership_id":"owner","reviewed_at":"2026-11-01T00:00:00Z","status":"CANCELLED"}` {
		t.Fatalf("restored pending claim: %s / %v", closed, err)
	}
	verified := json.RawMessage(`{"email_change_id":"request","email_change_ownership_id":"owner","status":"VERIFIED","consumed_at":"2026-11-01T00:00:00Z"}`)
	history, err := convertSiteClaim(8, verified)
	if err != nil || string(history) != string(verified) {
		t.Fatalf("restored verified claim: %s / %v", history, err)
	}
}
