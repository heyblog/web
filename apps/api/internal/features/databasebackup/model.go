package databasebackup

import (
	"errors"
	"strings"
	"time"
)

const (
	Path                                 = "/api/web/management/database-backup"
	FileLimit                      int64 = 512 << 20
	BodyLimit                            = FileLimit + 1<<20
	Timeout                              = 30 * time.Minute
	Format                               = "heyblog.database-backup"
	annotationSchemaVersion              = 7
	emailChangeSchemaVersion             = 8
	monitoringSchemaVersion              = 9
	annotationStagesSchemaVersion        = 10
	aiOperatedSchemaVersion              = 11
	ledgerSchemaVersion                  = 12
	removalCycleSchemaVersion            = 13
	urlClassificationSchemaVersion       = 14
	registrySchemaVersion                = 15
	schemaVersion                        = 16
)

var (
	ErrInvalid  = errors.New("invalid database backup")
	ErrTarget   = errors.New("database restore target or administrator mapping is invalid")
	ErrTooLarge = errors.New("database backup exceeds size limit")
)

// Table order follows foreign-key dependencies. Self-references are deferred by
// the controlled restore entry point and checked before commit.
var legacyTableNames = []string{
	"identity.users", "identity.oauth_identities", "identity.email_verification_codes",
	"identity.password_reset_tokens", "identity.user_management_permissions",
	"identity.api_clients", "identity.api_client_scopes", "identity.api_keys",
	"directory.tags", "directory.tag_cascades",
	"directory.tag_identity_aliases", "directory.tag_assignment_archive",
	"directory.software_components", "directory.software_component_dependencies", "directory.site_sources",
	"directory.sites", "directory.site_feeds", "directory.site_icons", "directory.site_resources",
	"directory.site_software_components", "directory.site_origins", "directory.site_tags",
	"directory.site_claims", "directory.site_claim_attachments", "directory.site_ownerships", "directory.site_ownership_events",
	"directory.site_audits", "directory.site_changes", "directory.site_annotation_history", "directory.owner_friend_link_requests",
	"directory.site_metrics", "directory.site_metric_events",
	"content.articles", "content.article_tags", "content.announcements", "content.announcement_revisions",
	"directory.site_monitoring_rounds",
	"operations.request_configs", "operations.task_settings", "operations.workers",
	"operations.schedules", "operations.runs", "operations.targets",
	"operations.signing_policy", "operations.signing_keys", "operations.signing_events",
	"operations.request_attempts", "operations.feed_documents", "operations.feed_items", "operations.route_state",
	"operations.task_events", "operations.task_idempotency", "operations.platform_backoff", "operations.request_statistics",
}

type Header struct {
	Format                string    `json:"format"`
	Version               int       `json:"version"`
	SchemaVersion         int       `json:"schema_version"`
	GeneratedAt           time.Time `json:"generated_at"`
	SourceRevision        string    `json:"source_revision"`
	ExcludedSystemAdminID string    `json:"excluded_system_admin_id,omitempty"`
}

type Dataset struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type Manifest struct {
	Dataset
	SHA256 string `json:"sha256"`
}

type GraphCounts struct {
	Vertices int64 `json:"vertices"`
	Edges    int64 `json:"edges"`
}

type Issue struct {
	Code    string `json:"code"`
	Dataset string `json:"dataset,omitempty"`
}

type SourceAdmin struct {
	ID       string  `json:"id"`
	Username string  `json:"username"`
	Issues   []Issue `json:"issues"`
}

type Inspection struct {
	SourceAdmins          []SourceAdmin `json:"source_admins"`
	TargetAdmins          int           `json:"target_admins"`
	TargetDatasets        []Dataset     `json:"target_datasets"`
	TargetGraph           GraphCounts   `json:"target_graph"`
	DiscardsTasks         bool          `json:"discards_tasks"`
	SHA256                string        `json:"sha256"`
	Version               int           `json:"version"`
	SchemaVersion         int           `json:"schema_version"`
	GeneratedAt           time.Time     `json:"generated_at"`
	ExcludedSystemAdminID string        `json:"excluded_system_admin_id"`
	RetainedSystemAdminID string        `json:"retained_system_admin_id"`
	Datasets              []Dataset     `json:"datasets"`
	Graph                 GraphCounts   `json:"graph"`
	TargetReady           bool          `json:"target_ready"`
	Issues                []Issue       `json:"issues"`
	CanRestore            bool          `json:"can_restore"`
}

type AdminMapping struct {
	SourceID string `json:"source_id"`
	TargetID string `json:"target_id"`
}

type Restoration struct {
	Status       string       `json:"status"`
	SHA256       string       `json:"sha256"`
	Datasets     []Dataset    `json:"datasets"`
	Graph        GraphCounts  `json:"graph"`
	AdminMapping AdminMapping `json:"admin_mapping"`
}

func tablesForSchema(version int) []string {
	names := legacyTableNames
	if version >= registrySchemaVersion {
		return tableNames
	}
	result := make([]string, 0, len(names))
	for _, name := range names {
		if version < ledgerSchemaVersion && name == "directory.site_changes" {
			continue
		}
		if version < monitoringSchemaVersion && (strings.HasPrefix(name, "operations.") || name == "directory.site_monitoring_rounds") {
			continue
		}
		if version < annotationSchemaVersion && name == "directory.site_annotation_history" {
			continue
		}
		if version < 6 && name == "directory.site_claim_attachments" {
			continue
		}
		result = append(result, name)
	}
	return result
}
