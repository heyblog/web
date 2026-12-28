//go:build integration

package integration_test

import (
	"encoding/json"
	"io"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type backupData struct {
	Tables map[string][]map[string]any `json:"tables"`
	Graph  map[string][]map[string]any `json:"graph"`
}

func readBackupData(t *testing.T, file *os.File) backupData {
	t.Helper()
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(file)
	decoder.UseNumber()
	var data backupData
	if err := decoder.Decode(&data); err != nil {
		t.Fatal(err)
	}
	return data
}

func compareDatabaseBackups(t *testing.T, source, target *os.File, oldAdmin, newAdmin string) {
	t.Helper()
	want, got := readBackupData(t, source), readBackupData(t, target)
	if len(want.Tables) != 56 || len(got.Tables) != 56 {
		t.Fatal("incomplete table inventory")
	}
	for table, rows := range want.Tables {
		if table == "identity.users" {
			rows = slices.DeleteFunc(rows, func(r map[string]any) bool { return r["id"] == oldAdmin })
			got.Tables[table] = slices.DeleteFunc(got.Tables[table], func(r map[string]any) bool { return r["id"] == newAdmin })
		}
		if slices.Contains([]string{"identity.email_verification_codes", "identity.password_reset_tokens", "identity.oauth_identities", "identity.user_management_permissions"}, table) {
			rows = slices.DeleteFunc(rows, func(r map[string]any) bool { return r["user_id"] == oldAdmin })
		}
		if len(rows) == 0 && (!strings.HasPrefix(table, "operations.") || strings.HasPrefix(table, "operations.feed_")) {
			t.Errorf("roundtrip fixture has no rows for %s", table)
		}
		for _, row := range rows {
			if (table == "identity.email_verification_codes" || table == "identity.password_reset_tokens") && row["consumed_at"] == nil {
				i := slices.IndexFunc(got.Tables[table], func(r map[string]any) bool { return r["id"] == row["id"] })
				if i < 0 || got.Tables[table][i]["consumed_at"] == nil {
					t.Fatalf("restored %s credential missing or still usable", table)
				}
				row["consumed_at"] = got.Tables[table][i]["consumed_at"]
			}
			// The fixture deliberately references an obsolete ownership generation.
			if table == "site_relations.owner_friend_link_requests" && row["status"] == "PENDING" {
				row["status"] = "CANCELLED"
				if i := slices.IndexFunc(got.Tables[table], func(r map[string]any) bool { return r["id"] == row["id"] }); i >= 0 {
					row["updated_at"] = got.Tables[table][i]["updated_at"]
				}
			}
			if table == "operations.signing_policy" {
				row["initialized"], row["suspended"] = true, true
				revision, err := row["revision"].(json.Number).Int64()
				if err != nil {
					t.Fatal(err)
				}
				row["revision"] = json.Number(strconv.FormatInt(revision+1, 10))
			}
			if table == "operations.request_configs" || table == "operations.schedules" {
				row["enabled"] = false
			}
			for _, field := range []string{"created_by", "updated_by", "granted_by", "revoked_by", "reviewed_by", "published_by", "archived_by", "changed_by", "owner_id", "user_id", "actor_id", "submitter_user_id", "identified_by"} {
				if row[field] == oldAdmin {
					row[field] = newAdmin
				}
			}
			if table == "site_registry.sites" {
				previous, err := strconv.ParseInt(row["monitoring_generation"].(string), 10, 64)
				if err != nil {
					t.Fatal(err)
				}
				row["monitoring_generation"] = strconv.FormatInt(previous+1, 10)
				row["status"], row["access_scope"], row["last_checked_at"] = nil, nil, nil
			}
			if table == "site_relations.site_claim_attachments" {
				row["status"] = "DELETED"
				row["storage_key"] = ""
				row["storage_identity"] = ""
				for _, key := range []string{"cleanup_requested_at", "archive_at", "purge_at"} {
					row[key] = nil
				}
			}
			if table == "taxonomy.tag_assignment_archive" {
				if snapshot, ok := row["snapshot"].(map[string]any); ok && snapshot["actor_id"] == oldAdmin {
					snapshot["actor_id"] = newAdmin
				}
			}
			if table == "site_registry.site_origins" {
				metadata, ok := row["metadata"].(map[string]any)
				if ok && (metadata["channel"] == "ACCOUNT_SUBMISSION" || metadata["channel"] == "OWNER_FRIEND_LINK") {
					if metadata["user_id"] == oldAdmin {
						metadata["user_id"] = newAdmin
					}
					if recommendations, ok := metadata["recommendations"].([]any); ok {
						for _, item := range recommendations {
							if recommendation, ok := item.(map[string]any); ok && recommendation["user_id"] == oldAdmin {
								recommendation["user_id"] = newAdmin
							}
						}
					}
				}
			}
			if table == "site_review.site_audits" {
				for _, field := range []string{"base_snapshot", "proposed_snapshot", "final_snapshot"} {
					if snapshot, ok := row[field].(map[string]any); ok {
						if snapshot["confirmed_by"] == oldAdmin {
							snapshot["confirmed_by"] = newAdmin
						}
					}
				}
			}
			if table == "site_review.site_annotation_history" {
				if snapshot, ok := row["after_snapshot"].(map[string]any); ok && snapshot["confirmed_by"] == oldAdmin {
					snapshot["confirmed_by"] = newAdmin
				}
			}
		}
		if !reflect.DeepEqual(sortedBackupRows(t, rows), sortedBackupRows(t, got.Tables[table])) {
			t.Errorf("restored content differs for %s", table)
		}
	}
	if !reflect.DeepEqual(want.Graph, got.Graph) {
		t.Error("restored graph differs")
	}
}

func sortedBackupRows(t *testing.T, rows []map[string]any) []string {
	t.Helper()
	result := make([]string, 0, len(rows))
	for _, row := range rows {
		encoded, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		result = append(result, string(encoded))
	}
	slices.Sort(result)
	return result
}
