-- +goose Up

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_tables() RETURNS text[]
LANGUAGE sql IMMUTABLE AS $$
 SELECT ARRAY[
 'identity.users','identity.oauth_identities','identity.email_verification_codes','identity.password_reset_tokens','identity.user_management_permissions',
 'identity.api_clients','identity.api_client_scopes','identity.api_keys',
 'taxonomy.tags','taxonomy.tag_cascades','taxonomy.tag_identity_aliases','taxonomy.tag_assignment_archive',
 'taxonomy.software_components','taxonomy.software_component_dependencies','site_registry.site_sources',
 'site_registry.sites','blog.blogs','site_review.profile_snapshots','blog.site_feeds','blog.site_icons','blog.site_resources','blog.site_software_components','site_registry.site_origins','blog.site_tags',
 'site_relations.site_claims','site_relations.site_claim_attachments','site_relations.site_ownerships','site_relations.site_ownership_events',
 'site_review.site_audits','site_review.site_changes','site_review.site_annotation_history','site_relations.owner_friend_link_requests','site_registry.site_metrics','site_registry.site_metric_events',
 'content.articles','content.article_tags','content.announcements','content.announcement_revisions',
 'monitoring.site_monitoring_rounds',
 'operations.request_configs','operations.task_settings','operations.workers','operations.schedules','operations.runs','operations.targets',
 'operations.signing_policy','operations.signing_keys','operations.signing_events','operations.request_attempts',
 'operations.feed_documents','operations.feed_items','operations.route_state',
 'operations.task_events','operations.task_idempotency','operations.platform_backoff','operations.request_statistics']::text[];
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_encode_row(p_table text, p_row jsonb) RETURNS jsonb
    LANGUAGE plpgsql STABLE
    SET search_path TO 'pg_catalog'
    AS $$
DECLARE col record;
BEGIN
 IF p_table <> 'directory.sites' AND NOT p_table=ANY(directory.backup_tables()) THEN RAISE EXCEPTION 'unsupported backup dataset'; END IF;
 FOR col IN SELECT attname,atttypid FROM pg_attribute WHERE attrelid=p_table::regclass AND attnum>0 AND NOT attisdropped LOOP
  IF p_row->col.attname <> 'null'::jsonb THEN
   IF col.atttypid='bytea'::regtype THEN
    p_row:=jsonb_set(p_row,ARRAY[col.attname],to_jsonb(encode((p_row->>col.attname)::bytea,'base64')));
   ELSIF col.atttypid='int8'::regtype THEN
    p_row:=jsonb_set(p_row,ARRAY[col.attname],to_jsonb(p_row->>col.attname));
   END IF;
  END IF;
 END LOOP;
 RETURN p_row;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_restore_row(p_table text, p_row jsonb, p_source uuid, p_target uuid) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog'
    SET "TimeZone" TO 'UTC'
    AS $_$
DECLARE col record; columns_ text; original jsonb; written jsonb;
BEGIN
 IF NOT directory.backup_restore_is_active() OR (p_table <> 'directory.sites' AND NOT p_table=ANY(directory.backup_tables())) THEN RAISE EXCEPTION 'restore not active'; END IF;
 IF p_table='identity.users' AND (p_row->>'role'='SYS_ADMIN' OR p_row->>'id'=p_source::text OR p_row->>'id'=p_target::text) THEN RAISE EXCEPTION 'excluded administrator in backup'; END IF;
 IF p_table=ANY(ARRAY['identity.oauth_identities','identity.email_verification_codes','identity.password_reset_tokens','identity.user_management_permissions']) AND p_row->>'user_id'=p_source::text THEN RAISE EXCEPTION 'excluded administrator authentication in backup'; END IF;
 IF (SELECT array_agg(key ORDER BY key COLLATE "C") FROM jsonb_object_keys(p_row) key) IS DISTINCT FROM
    (SELECT array_agg(attname::text ORDER BY attname::text COLLATE "C") FROM pg_attribute WHERE attrelid=p_table::regclass AND attnum>0 AND NOT attisdropped) THEN RAISE EXCEPTION 'backup columns mismatch'; END IF;
 FOR col IN SELECT a.attname FROM pg_constraint c JOIN pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=ANY(c.conkey)
  WHERE c.conrelid=p_table::regclass AND c.confrelid='identity.users'::regclass LOOP
  IF p_row->>col.attname=p_source::text THEN p_row:=jsonb_set(p_row,ARRAY[col.attname],to_jsonb(p_target::text)); END IF;
 END LOOP;
 IF p_table=ANY(ARRAY['site_review.site_audits','site_review.site_changes','site_review.profile_snapshots','site_review.site_annotation_history','taxonomy.tag_identity_aliases','taxonomy.tag_assignment_archive']) THEN
  FOR col IN SELECT attname FROM pg_attribute WHERE attrelid=p_table::regclass AND atttypid='jsonb'::regtype AND attnum>0 AND NOT attisdropped LOOP
   p_row:=jsonb_set(p_row,ARRAY[col.attname],directory.backup_map_history(p_row->col.attname,p_source,p_target));
  END LOOP;
 END IF;
 IF p_table='site_registry.site_origins' AND p_row->'metadata'->>'channel'=ANY(ARRAY['ACCOUNT_SUBMISSION','OWNER_FRIEND_LINK']) THEN
  IF p_row->'metadata'->>'user_id'=p_source::text THEN
   p_row:=jsonb_set(p_row,'{metadata,user_id}',to_jsonb(p_target::text));
  END IF;
  IF jsonb_typeof(p_row->'metadata'->'recommendations')='array' THEN
   p_row:=jsonb_set(p_row,'{metadata,recommendations}',(SELECT COALESCE(jsonb_agg(CASE WHEN item->>'user_id'=p_source::text THEN jsonb_set(item,'{user_id}',to_jsonb(p_target::text)) ELSE item END),'[]') FROM jsonb_array_elements(p_row->'metadata'->'recommendations') item));
  END IF;
 END IF;
 original:=p_row;
 FOR col IN SELECT attname FROM pg_attribute WHERE attrelid=p_table::regclass AND atttypid='bytea'::regtype AND attnum>0 AND NOT attisdropped LOOP
  IF p_row->col.attname<>'null'::jsonb THEN p_row:=jsonb_set(p_row,ARRAY[col.attname],to_jsonb(decode(p_row->>col.attname,'base64')::text)); END IF;
 END LOOP;
 SELECT string_agg(quote_ident(attname),',' ORDER BY attnum) INTO columns_ FROM pg_attribute WHERE attrelid=p_table::regclass AND attnum>0 AND NOT attisdropped AND attgenerated='';
 EXECUTE format('INSERT INTO %s (%s) SELECT %s FROM jsonb_populate_record(NULL::%s,$1) RETURNING to_jsonb(%s.*)',p_table,columns_,columns_,p_table,p_table) INTO written USING p_row;
 IF p_table='directory.sites' AND original->>'blog_status'<>'BLOG' THEN
  original:=original||'{"basic_annotated":false,"friends_annotated":false}'::jsonb;
 END IF;
 IF directory.backup_encode_row(p_table,written)<>original THEN RAISE EXCEPTION 'restored row differs from backup'; END IF;
END;
$_$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_target_issues(p_admin uuid) RETURNS SETOF text
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path TO pg_catalog AS $$
DECLARE dataset text; occupied boolean;
BEGIN
 IF (SELECT count(*) FROM identity.users)<>1 OR NOT EXISTS(SELECT 1 FROM identity.users WHERE id=p_admin AND role='SYS_ADMIN' AND access_status='ACTIVE' AND deleted_at IS NULL) THEN
  RETURN NEXT 'target_admin_invalid';
 END IF;
 FOREACH dataset IN ARRAY directory.backup_tables() LOOP
  IF dataset=ANY(ARRAY['identity.users','identity.oauth_identities','identity.email_verification_codes','identity.password_reset_tokens',
   'identity.user_management_permissions','taxonomy.tags','taxonomy.tag_cascades','taxonomy.tag_identity_aliases',
   'taxonomy.software_components','operations.schedules','operations.signing_policy','operations.request_configs',
   'operations.task_settings','operations.platform_backoff']) THEN CONTINUE; END IF;
  EXECUTE format('SELECT EXISTS(SELECT 1 FROM %s)',dataset) INTO occupied;
  IF occupied THEN RETURN NEXT 'target_not_empty'; RETURN; END IF;
 END LOOP;
 IF (SELECT count(*) FROM operations.signing_policy)<>1 OR NOT EXISTS(SELECT 1 FROM operations.signing_policy
  WHERE id=1 AND enabled AND carrier='both' AND ttl_seconds=300 AND revision=1) THEN RETURN NEXT 'target_seed_changed'; END IF;
 IF (SELECT count(*) FROM operations.schedules)<>2 OR EXISTS(SELECT 1 FROM operations.schedules
  WHERE enabled OR archived OR next_at IS NOT NULL OR revision<>1
  OR configuration->>'request_config_id' IS DISTINCT FROM request_config_id::text
  OR configuration-ARRAY['request_config_id'] <> '{"mode":"interval","interval_seconds":3600,"cron":"","timezone":"Asia/Shanghai","scope":"all","site_ids":[],"concurrency":2,"feed_mode":"all","run_timeout_seconds":86400}'::jsonb)
  OR NOT EXISTS(SELECT 1 FROM operations.schedules WHERE kind='monitor' AND name='站点双路检测')
  OR NOT EXISTS(SELECT 1 FROM operations.schedules WHERE kind='rss' AND name='RSS 抓取') THEN RETURN NEXT 'target_seed_changed'; END IF;
 IF (SELECT count(*) FROM operations.request_configs)<>3 OR EXISTS(SELECT 1 FROM operations.request_configs c
  WHERE NOT enabled OR archived OR revision<>1
  OR parameters IS DISTINCT FROM ('{"headers":{},"timeout_seconds":8,"interval_ms":1000,"retries":0,"max_redirects":3,"signed":true,"carrier":"both","ttl_seconds":300}'::jsonb
   || jsonb_build_object('user_agent',CASE WHEN purpose='verification' THEN 'HeyBlog-Verification' ELSE 'HeyBlog/1.0' END))
  OR purpose<>'verification' AND NOT EXISTS(SELECT 1 FROM operations.schedules s WHERE s.request_config_id=c.id AND s.kind=c.purpose AND s.name=c.name)
  OR purpose='verification' AND name<>'HTTP 认证') THEN RETURN NEXT 'target_seed_changed'; END IF;
 IF (SELECT count(*) FROM operations.task_settings)<>1 OR NOT EXISTS(SELECT 1 FROM operations.task_settings s
  JOIN operations.request_configs c ON c.id=s.verification_config_id WHERE s.id=1 AND c.purpose='verification') THEN RETURN NEXT 'target_seed_changed'; END IF;
 IF (SELECT count(*) FROM operations.platform_backoff)<>2 OR EXISTS(SELECT 1 FROM operations.platform_backoff
  WHERE retry_at IS NOT NULL OR reason<>'' OR stage<>0 OR probe_id IS NOT NULL OR probe_until IS NOT NULL) THEN RETURN NEXT 'target_seed_changed'; END IF;
 IF directory.backup_seed_fingerprint()<>'5f865e286d7181374a1d15c0efc64abc' THEN RETURN NEXT 'target_seed_changed'; END IF;
 IF EXISTS(SELECT 1 FROM directory.backup_graph_rows('vertices')) OR EXISTS(SELECT 1 FROM directory.backup_graph_rows('edges')) THEN RETURN NEXT 'target_graph_not_empty'; END IF;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_restore_begin_v8(p_admin uuid) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog'
    AS $$
DECLARE dataset text;
BEGIN
 IF NOT pg_try_advisory_xact_lock(728640312) THEN RAISE EXCEPTION 'restore running' USING ERRCODE='55P03'; END IF;
 PERFORM pg_advisory_xact_lock(74821953);
 FOREACH dataset IN ARRAY directory.backup_tables() LOOP
  IF dataset IN ('identity.users','identity.oauth_identities','identity.user_management_permissions') THEN
   -- Session checks read committed identities; writes remain blocked until restore completes.
   EXECUTE format('LOCK TABLE %s IN EXCLUSIVE MODE',dataset);
  ELSE
   EXECUTE format('LOCK TABLE %s IN ACCESS EXCLUSIVE MODE',dataset);
  END IF;
 END LOOP;
 LOCK TABLE directory_graph."_ag_label_vertex",directory_graph."_ag_label_edge",directory_graph."SiteRef",directory_graph."FRIEND_LINK" IN ACCESS EXCLUSIVE MODE;
 IF EXISTS(SELECT 1 FROM directory.backup_target_issues(p_admin)) THEN RAISE EXCEPTION 'target not initialized' USING ERRCODE='55000'; END IF;
 CREATE TEMP TABLE heyblog_restore_guard(transaction_id bigint NOT NULL) ON COMMIT DROP;
 REVOKE ALL ON TABLE pg_temp.heyblog_restore_guard FROM PUBLIC,api_runtime;
 INSERT INTO pg_temp.heyblog_restore_guard VALUES(txid_current());
 SET CONSTRAINTS ALL DEFERRED;
 PERFORM directory.backup_restore_graph_begin();
 DELETE FROM taxonomy.tag_identity_aliases;
 DELETE FROM taxonomy.tag_cascades;
 DELETE FROM taxonomy.tags;
 DELETE FROM taxonomy.software_components;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.backup_restore_finish(p_schema_version integer) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
BEGIN
    IF p_schema_version IS NULL OR p_schema_version NOT BETWEEN 3 AND 15 THEN
        RAISE EXCEPTION 'unsupported backup schema' USING ERRCODE = '22023';
    END IF;
    -- Validate all source vertices and edges before any legacy normalization.
    PERFORM directory.backup_restore_finish();
    SET CONSTRAINTS ALL DEFERRED;
    IF p_schema_version < 7 THEN
        UPDATE directory.sites AS site SET blog_status = 'BLOG'
        WHERE site.blog_status = 'UNREVIEWED' AND EXISTS (
            SELECT FROM site_review.site_audits AS audit WHERE audit.site_id = site.id
              AND audit.status = 'APPROVED' AND audit.action IN ('CREATE', 'UPDATE')
        );
    END IF;
    IF p_schema_version < 10 THEN
        PERFORM directory.backfill_annotation_stages();
    END IF;
    IF p_schema_version BETWEEN 10 AND 13 THEN
        SET CONSTRAINTS ALL IMMEDIATE;
        PERFORM directory.upgrade_annotation_history();
        SET CONSTRAINTS ALL DEFERRED;
    END IF;
    IF p_schema_version < 15 THEN
        PERFORM directory.archive_and_purge_legacy_non_blogs();
    END IF;
    PERFORM directory.check_non_blog_graph();
    PERFORM directory.reconcile_site_control();
    SET CONSTRAINTS ALL IMMEDIATE;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
DO $migration$
DECLARE expected text;
BEGIN
    SELECT md5(string_agg(n.nspname || '.' || c.relname || ':' || a.attname || ':' || a.atttypid::regtype::text || ':' || a.attgenerated::text,
                          ',' ORDER BY n.nspname, c.relname, a.attnum)) INTO expected
      FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
      JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
     WHERE n.nspname IN ('identity', 'directory', 'site_registry', 'blog', 'taxonomy', 'site_review', 'site_relations', 'monitoring', 'content', 'operations') AND c.relkind IN ('r', 'p');

    EXECUTE format($definition$
        CREATE OR REPLACE FUNCTION directory.backup_check_schema() RETURNS void
        LANGUAGE plpgsql STABLE SET search_path TO pg_catalog AS $body$
        DECLARE signature text;
        BEGIN
            SELECT md5(string_agg(n.nspname || '.' || c.relname || ':' || a.attname || ':' || a.atttypid::regtype::text || ':' || a.attgenerated::text,
                                  ',' ORDER BY n.nspname, c.relname, a.attnum)) INTO signature
              FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
              JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
             WHERE n.nspname IN ('identity', 'directory', 'site_registry', 'blog', 'taxonomy', 'site_review', 'site_relations', 'monitoring', 'content', 'operations') AND c.relkind IN ('r', 'p');
            IF signature <> %L THEN RAISE EXCEPTION 'unsupported backup schema' USING ERRCODE = '22023'; END IF;
        END $body$;
    $definition$, expected);
END $migration$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION directory.backup_restore_begin_v8(uuid) FROM PUBLIC, api_runtime;
REVOKE ALL ON FUNCTION directory.backup_restore_row(text, jsonb, uuid, uuid), directory.backup_restore_finish(integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION directory.backup_restore_row(text, jsonb, uuid, uuid), directory.backup_restore_finish(integer) TO api_runtime;
COMMENT ON FUNCTION directory.backup_tables() IS 'Schema-fourteen physical dataset inventory in foreign-key dependency order; older transfer names remain frozen.';
COMMENT ON FUNCTION directory.backup_check_schema() IS 'Checks all physical schemas in the URL registry and blog domain split.';
COMMENT ON FUNCTION directory.backup_restore_finish(integer) IS 'Verifies original graph coverage before legacy classification conversion, archives ineligible graph relationships and reconciles site control.';

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot downgrade registry backups; restore the previous database backup.'; END $$;
-- +goose StatementEnd
