-- name: TryAcquireImportLock :one
SELECT pg_try_advisory_xact_lock(hashtextextended(sqlc.arg(lock_name), 0));

-- name: ImportLockCapacity :one
SELECT current_setting('max_locks_per_transaction')::integer;

-- name: DirectoryIsEmpty :one
SELECT NOT EXISTS (
    SELECT 1 FROM site_registry.sites
    UNION ALL SELECT 1 FROM blog.site_feeds
    UNION ALL SELECT 1 FROM blog.site_resources
    UNION ALL SELECT 1 FROM blog.site_icons
    UNION ALL SELECT 1 FROM taxonomy.tags t WHERE NOT EXISTS (SELECT 1 FROM taxonomy.tag_identity_aliases a WHERE a.alias_kind='TAG' AND a.tag_id=t.id AND a.system_key IS NOT NULL)
    UNION ALL SELECT 1 FROM blog.site_tags
    -- The private-program placeholder is shipped by migrations and does not
    -- represent imported directory content.
    UNION ALL SELECT 1 FROM taxonomy.software_components
      WHERE normalized_name NOT IN ('其他', '其他（未公开）')
    UNION ALL SELECT 1 FROM taxonomy.software_component_dependencies
    UNION ALL SELECT 1 FROM blog.site_software_components
    UNION ALL SELECT 1 FROM site_registry.site_sources
    UNION ALL SELECT 1 FROM site_registry.site_origins
);

-- name: InsertSite :exec
WITH imported AS (
    INSERT INTO site_registry.sites (
        id, short_id, scheme, normalized_host, base_path, visibility, visibility_reason, joined_at, updated_at
    ) VALUES (
        sqlc.arg(id)::uuid, sqlc.arg(short_id), sqlc.arg(scheme), sqlc.arg(normalized_host),
        sqlc.arg(base_path), sqlc.arg(visibility), sqlc.narg(visibility_reason)::text,
        sqlc.arg(joined_at)::timestamptz, sqlc.arg(updated_at)::timestamptz
    ) RETURNING *
)
INSERT INTO site_review.profile_snapshots (site_id, profile)
SELECT i.id, to_jsonb(i) || jsonb_build_object(
    'name', sqlc.arg(name)::text, 'summary', sqlc.arg(summary)::text, 'is_ai_operated', false,
    'tag_cascade_id', (SELECT id FROM taxonomy.tag_cascades
        WHERE scope = 'SITE' AND taxonomy_key = 'other/topic-other-other')
) FROM imported AS i;

-- name: InsertFeed :exec
INSERT INTO blog.site_feeds (
    site_id,
    name,
    location_type,
    url_ref,
    external_url,
    url_key,
    format,
    is_enabled,
    is_default
) VALUES (
    sqlc.arg(site_id)::uuid,
    sqlc.arg(name),
    sqlc.arg(location_type),
    sqlc.narg(url_ref)::text,
    sqlc.narg(external_url)::text,
    sqlc.arg(url_key),
    sqlc.arg(format),
    sqlc.arg(is_enabled),
    sqlc.arg(is_default)
);

-- name: InsertResource :exec
INSERT INTO blog.site_resources (
    site_id,
    kind,
    location_type,
    url_ref,
    external_url,
    url_key
) VALUES (
    sqlc.arg(site_id)::uuid,
    sqlc.arg(kind),
    sqlc.arg(location_type),
    sqlc.narg(url_ref)::text,
    sqlc.narg(external_url)::text,
    sqlc.arg(url_key)
);

-- name: InsertImportedTag :exec
INSERT INTO taxonomy.tags(id,name,description,is_enabled)
VALUES(sqlc.arg(id)::uuid,sqlc.arg(name)::text,sqlc.arg(description)::text,sqlc.arg(is_enabled)::boolean)
ON CONFLICT(normalized_name) DO NOTHING;

-- name: InsertImportedTagAlias :exec
INSERT INTO taxonomy.tag_identity_aliases(alias_kind,alias_id,tag_id,snapshot)
SELECT 'TAG',sqlc.arg(alias_id)::uuid,t.id,jsonb_build_object('id',sqlc.arg(alias_id)::uuid,'name',sqlc.arg(name)::text)
FROM taxonomy.tags t WHERE t.normalized_name=lower(btrim(sqlc.arg(normalized_name)::text))
ON CONFLICT(alias_kind,alias_id) DO NOTHING;

-- name: InsertSiteTag :exec
INSERT INTO blog.site_tags (
    site_id,
    tag_id,
    role,
    assignment_source,
    position,
    note
) VALUES (
    sqlc.arg(site_id)::uuid,
    sqlc.arg(tag_id)::uuid,
    sqlc.arg(role),
    'IMPORTED',
    sqlc.arg(position),
    sqlc.narg(note)
);

-- name: InsertSoftwareComponent :exec
INSERT INTO taxonomy.software_components (
    id,
    name,
    normalized_name,
    description,
    homepage_url,
    repository_url,
    is_open_source,
    is_enabled
) VALUES (
    sqlc.arg(id)::uuid,
    sqlc.arg(name),
    sqlc.arg(normalized_name),
    sqlc.arg(description),
    sqlc.narg(homepage_url)::text,
    sqlc.narg(repository_url)::text,
    sqlc.arg(is_open_source),
    sqlc.arg(is_enabled)
);

-- name: InsertSoftwareDependency :exec
INSERT INTO taxonomy.software_component_dependencies (
    component_id,
    dependency_component_id,
    role
) VALUES (
    sqlc.arg(component_id)::uuid,
    sqlc.arg(dependency_component_id)::uuid,
    sqlc.arg(role)
);

-- name: InsertSiteSoftwareComponent :exec
INSERT INTO blog.site_software_components (
    site_id,
    component_id,
    role,
    evidence_source,
    first_identified_at,
    last_confirmed_at
) VALUES (
    sqlc.arg(site_id)::uuid,
    sqlc.arg(component_id)::uuid,
    sqlc.arg(role),
    'IMPORTED',
    sqlc.arg(identified_at)::timestamptz,
    sqlc.arg(identified_at)::timestamptz
);

-- name: InsertSource :one
INSERT INTO site_registry.site_sources (source_key, name, is_enabled)
VALUES (sqlc.arg(source_key), sqlc.arg(name), true)
RETURNING id;

-- name: InsertOrigin :exec
INSERT INTO site_registry.site_origins (
    site_id,
    source_id,
    external_reference,
    first_discovered_at,
    metadata
) VALUES (
    sqlc.arg(site_id)::uuid,
    sqlc.arg(source_id)::uuid,
    sqlc.arg(external_reference),
    sqlc.arg(first_discovered_at)::timestamptz,
    sqlc.arg(metadata)::jsonb
);

-- name: InsertFriendLinks :exec
SELECT site_relations.record_import_friend_link(
    link.source_site_id,
    link.target_url,
    link.target_host,
    'ACTIVE'
)
FROM jsonb_to_recordset(sqlc.arg(links)::jsonb) AS link(
    source_site_id uuid,
    target_url text,
    target_host text
);
