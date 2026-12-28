package databasebackup

// Names before schema fifteen are immutable transfer contracts. The current
// schema moves their owners but preserves identifiers and row shapes, except
// for the composed legacy site profile split by the guarded restore function.
var registryDatasets = map[string]string{
	"directory.owner_friend_link_requests":      "site_relations.owner_friend_link_requests",
	"directory.site_annotation_history":         "site_review.site_annotation_history",
	"directory.site_audits":                     "site_review.site_audits",
	"directory.site_changes":                    "site_review.site_changes",
	"directory.site_claim_attachments":          "site_relations.site_claim_attachments",
	"directory.site_claims":                     "site_relations.site_claims",
	"directory.site_feeds":                      "blog.site_feeds",
	"directory.site_icons":                      "blog.site_icons",
	"directory.site_metric_events":              "site_registry.site_metric_events",
	"directory.site_metrics":                    "site_registry.site_metrics",
	"directory.site_monitoring_rounds":          "monitoring.site_monitoring_rounds",
	"directory.site_origins":                    "site_registry.site_origins",
	"directory.site_ownership_events":           "site_relations.site_ownership_events",
	"directory.site_ownerships":                 "site_relations.site_ownerships",
	"directory.site_resources":                  "blog.site_resources",
	"directory.site_software_components":        "blog.site_software_components",
	"directory.site_sources":                    "site_registry.site_sources",
	"directory.site_tags":                       "blog.site_tags",
	"directory.sites":                           "site_registry.sites",
	"directory.software_component_dependencies": "taxonomy.software_component_dependencies",
	"directory.software_components":             "taxonomy.software_components",
	"directory.tag_assignment_archive":          "taxonomy.tag_assignment_archive",
	"directory.tag_cascades":                    "taxonomy.tag_cascades",
	"directory.tag_identity_aliases":            "taxonomy.tag_identity_aliases",
	"directory.tags":                            "taxonomy.tags",
}

var tableNames = registryTables()

func registryTables() []string {
	result := make([]string, 0, len(legacyTableNames)+2)
	for _, name := range legacyTableNames {
		result = append(result, registryDataset(name))
		if name == "directory.sites" {
			result = append(result, "blog.blogs", "site_review.profile_snapshots")
		}
	}
	return result
}

func registryDataset(name string) string {
	if current, ok := registryDatasets[name]; ok {
		return current
	}
	return name
}

func legacyDataset(name string) string {
	for legacy, current := range registryDatasets {
		if current == name {
			return legacy
		}
	}
	return name
}

func (doc document) restoreDataset(name string) string {
	if doc.header.SchemaVersion < registrySchemaVersion && name == "directory.sites" {
		return name
	}
	return registryDataset(name)
}
