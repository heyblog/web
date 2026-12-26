package databasebackup

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

func TestRegistryBackupInventoryRejectsMixedSchemaNames(t *testing.T) {
	for _, version := range []int{14, 15} {
		source := fixtureDocumentForSchema(t, version)
		from, to := "directory.sites", "site_registry.sites"
		if version == 15 {
			from, to = to, from
		}
		// Both the manifest and table section agree, but the declared schema must
		// still reject a mixed inventory.
		mixed := bytes.ReplaceAll(source, []byte(from), []byte(to))
		if _, err := readDocument(bytes.NewReader(mixed), nil); !errors.Is(err, ErrInvalid) {
			t.Fatalf("schema %d accepted mixed inventory: %v", version, err)
		}
	}
	for _, name := range []string{"site_registry.sites", "blog.blogs", "site_review.profile_snapshots"} {
		if !slices.Contains(tablesForSchema(15), name) {
			t.Fatalf("current inventory missing %s", name)
		}
		if slices.Contains(tablesForSchema(14), name) {
			t.Fatalf("legacy inventory contains %s", name)
		}
	}
}

func TestRegistryBackupConversionPreservesProfilesAndResetsObservations(t *testing.T) {
	doc := document{header: Header{SchemaVersion: 15}}
	parent := json.RawMessage(`{"id":"00000000-0000-0000-0000-000000000001","access_scope":"CN","status":"OK","last_checked_at":"2026-01-01T00:00:00Z","monitoring_generation":"9007199254740993","blog_status":"BLOG"}`)
	converted, err := doc.convertRow("site_registry.sites", parent)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(converted, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["monitoring_generation"]) != `"9007199254740994"` || string(fields["status"]) != "null" || string(fields["blog_status"]) != `"BLOG"` {
		t.Fatalf("incorrect parent conversion: %s", converted)
	}
	for _, name := range []string{"blog.blogs", "site_review.profile_snapshots"} {
		original := json.RawMessage(`{"profile":{"number":9007199254740993,"history":"preserved"}}`)
		got, err := doc.convertRow(name, original)
		if err != nil || !bytes.Equal(got, original) {
			t.Fatalf("%s profile changed: %s, %v", name, got, err)
		}
	}
	if _, err := doc.convertRow("site_registry.sites", json.RawMessage(`{"access_scope":"invalid","status":null,"last_checked_at":null}`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid parent monitoring source accepted: %v", err)
	}
}

func TestRegistryRestoreRetainsLegacyComposedSiteInput(t *testing.T) {
	legacy := document{header: Header{SchemaVersion: 14}}
	for _, pair := range [][2]string{{"directory.sites", "directory.sites"}, {"directory.site_audits", "site_review.site_audits"}, {"directory.site_claims", "site_relations.site_claims"}, {"identity.users", "identity.users"}} {
		if got := legacy.restoreDataset(pair[0]); got != pair[1] {
			t.Fatalf("%s mapped to %s", pair[0], got)
		}
	}
	current := document{header: Header{SchemaVersion: 15}}
	if got := current.restoreDataset("site_registry.sites"); got != "site_registry.sites" {
		t.Fatal(got)
	}
}
