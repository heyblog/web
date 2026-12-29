-- +goose Up
ALTER TABLE identity.api_client_scopes DROP CONSTRAINT api_client_scopes_scope_check,
 ADD CONSTRAINT api_client_scopes_scope_check CHECK (scope IN ('data_import.write','example.call','site_check.read','site_check.write'));

-- The ledger and its JSON states already round-trip through portable backups.
CREATE UNIQUE INDEX site_check_request ON site_review.site_changes(batch_id)
 WHERE kind IN ('SITE_REDIRECT','SITE_ADDRESS','SITE_INVALID');
CREATE INDEX site_redirect_source ON site_review.site_changes(site_id) WHERE kind='SITE_REDIRECT';
CREATE INDEX site_redirect_url ON site_review.site_changes((after_state->'check'->>'originalUrl'))
 WHERE kind IN ('SITE_REDIRECT','SITE_ADDRESS');
CREATE INDEX site_redirect_target ON site_review.site_changes((after_state->'check'->>'targetId'))
 WHERE kind='SITE_REDIRECT';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.site_blocker(p_site uuid, p_host text) RETURNS text
LANGUAGE sql STABLE AS $$
 SELECT CASE WHEN EXISTS (SELECT FROM site_review.site_audits a WHERE a.status='PENDING' AND
              (a.site_id=p_site OR (a.action='CREATE' AND a.proposed_snapshot->>'normalized_host'=p_host))) THEN 'pending'
             WHEN EXISTS (SELECT FROM site_relations.site_ownerships WHERE site_id=p_site) THEN 'owned'
             WHEN EXISTS (SELECT FROM site_review.site_changes WHERE site_id=p_site AND kind='SITE_REDIRECT') THEN 'redirected'
             ELSE '' END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION site_relations.redirect_friends(old_id uuid,new_id uuid,choices jsonb) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
DECLARE
 dest site_registry.sites;
 edge record;
 selected text;
BEGIN
 PERFORM FROM site_registry.sites WHERE id IN (old_id,new_id) ORDER BY id FOR UPDATE;
 PERFORM directory.lock_friend_graph_write();
 SELECT * INTO STRICT dest FROM site_registry.sites WHERE id=new_id AND blog_status='BLOG' AND visibility<>'REMOVED';
 IF old_id=new_id OR directory.site_blocker(new_id,dest.normalized_host)<>'' OR NOT EXISTS (
   SELECT FROM site_registry.sites s WHERE s.id=old_id AND s.visibility='HIDDEN'
     AND directory.site_blocker(old_id,s.normalized_host)=''
 ) THEN RAISE EXCEPTION 'ineligible redirect' USING ERRCODE='23514'; END IF;
 FOR edge IN
   WITH original AS (SELECT normalized_host FROM site_registry.sites WHERE id=old_id)
   SELECT 'out:'||o.target_host AS field, new_id AS src, o.target_host AS host,o.target_url AS url,
          o.link_status AS prior,n.link_status AS existing,o.created_at_ms, greatest(o.updated_at_ms,n.updated_at_ms) AS changed
     FROM directory.list_recorded_friend_links(old_id) o
     LEFT JOIN directory.list_recorded_friend_links(new_id) n USING(target_host)
    WHERE o.target_host<>dest.normalized_host
   UNION ALL
   SELECT 'in:'||i.source_site_id,i.source_site_id,dest.normalized_host,dest.scheme||'://'||dest.normalized_host||dest.base_path,
          i.link_status,n.link_status,i.created_at_ms,greatest(i.updated_at_ms,n.updated_at_ms)
     FROM directory.graph_incoming_links((SELECT normalized_host FROM original)) i
     LEFT JOIN directory.graph_incoming_links(dest.normalized_host) n USING(source_site_id)
    WHERE i.source_site_id<>new_id
 LOOP
   selected:=edge.prior;
   IF edge.existing IS NOT NULL AND edge.existing<>edge.prior THEN
    CASE choices->>edge.field WHEN 'target' THEN selected:=edge.existing;
     WHEN 'source' THEN selected:=edge.prior;
     ELSE RAISE EXCEPTION 'unresolved link' USING ERRCODE='23514'; END CASE;
   END IF;
   -- Retained links may have a URL_INVALID peer. Only move an existing relationship.
   PERFORM directory.merge_friend_link_graph_unchecked(edge.src,edge.host,edge.url,selected,edge.created_at_ms,edge.changed);
 END LOOP;
 PERFORM directory.purge_site_friend_edges(old_id);
 UPDATE runtime_cache.public_graph_revision SET revision=revision+1 WHERE singleton;
END $$;
-- +goose StatementEnd
COMMENT ON FUNCTION site_relations.redirect_friends(uuid,uuid,jsonb) IS 'Moves existing incoming and outgoing AGE edges to a confirmed blog, preserving chronology and resolving duplicate statuses.';
REVOKE ALL ON FUNCTION site_relations.redirect_friends(uuid,uuid,jsonb) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION site_relations.redirect_friends(uuid,uuid,jsonb) TO api_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION directory.move_site_ref(p_site_id uuid, p_old_host text, p_new_host text, p_new_scheme text, p_new_base_path text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog AS $$
DECLARE incoming record;
BEGIN
 PERFORM directory.lock_friend_graph_write();
 IF p_old_host<>p_new_host THEN
   PERFORM directory.move_site_ref_unchecked(p_site_id,p_old_host,p_new_host,p_new_scheme,p_new_base_path);
   RETURN;
 END IF;
 -- A canonical URL refresh must also reach retained URL_INVALID peers.
 -- The trigger only updates existing edges, never creates a new endpoint.
 PERFORM pg_advisory_xact_lock(hashtextextended('site-ref:' || p_new_host,0));
 FOR incoming IN SELECT * FROM directory.graph_incoming_links(p_new_host) LOOP
   PERFORM directory.merge_friend_link_graph_unchecked(incoming.source_site_id,p_new_host,
    directory.canonical_site_url(p_new_scheme,p_new_host,p_new_base_path),
    incoming.link_status,incoming.created_at_ms,incoming.updated_at_ms);
 END LOOP;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Cannot downgrade site check history, restore the previous database backup.'; END $$;
-- +goose StatementEnd
