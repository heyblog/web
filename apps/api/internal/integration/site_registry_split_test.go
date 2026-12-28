//go:build integration

package integration_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"heyblog-api/internal/features/siteaudit"
)

func TestSiteRegistryMigrationPreservesIdentityAndEvidence(t *testing.T) {
	f := newAuditMigrationFixture(t)
	ctx := t.Context()
	_, err := f.provider.UpTo(ctx, 31)
	require.NoError(t, err)
	ids := map[string]string{}
	profiles := map[string]string{}
	for i, status := range []string{"BLOG", "HYBRID", "NON_BLOG", "UNREVIEWED"} {
		var id, profile string
		err = f.pool.QueryRow(ctx, `INSERT INTO directory.sites(short_id,name,summary,normalized_host,base_path,blog_status,is_ai_operated)
   VALUES($1,$2,'preserved summary',$3,'/blog',$4,true) RETURNING id::text,to_jsonb(sites)::text`, fmt.Sprintf("Split%04d", i), status+" name", fmt.Sprintf("split-%d.example.test", i), status).Scan(&id, &profile)
		require.NoError(t, err)
		ids[status], profiles[status] = id, profile
	}
	_, err = f.pool.Exec(ctx, `SELECT directory.upsert_friend_link($1,'https://split-1.example.test/blog','split-1.example.test','ACTIVE')`, ids["BLOG"])
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, `SELECT directory.upsert_friend_link($1,'https://split-0.example.test/blog','split-0.example.test','ACTIVE')`, ids["HYBRID"])
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, `
 INSERT INTO identity.users(email,username,display_name) VALUES('split-owner@example.test','split_owner','Owner');
 INSERT INTO directory.site_ownerships(site_id,user_id,address)
 SELECT s.id,u.id,'https://split-0.example.test/blog' FROM directory.sites s CROSS JOIN identity.users u
 WHERE s.short_id='Split0000' AND u.username='split_owner';
 INSERT INTO directory.site_audits(lookup_secret_hash,action,site_id,base_revision,base_snapshot,proposed_snapshot,request_reason)
 SELECT decode(repeat('ca',32),'hex'),'UPDATE',id,revision,to_jsonb(s),'{}','Preserved review' FROM directory.sites s WHERE short_id='Split0001';
 INSERT INTO directory.tags(name) VALUES('Migration warning');
 INSERT INTO directory.site_tags(site_id,tag_id,role)
 SELECT s.id,t.id,'WARNING' FROM directory.sites s CROSS JOIN LATERAL (SELECT id FROM directory.tags WHERE name='Migration warning' LIMIT 1) t WHERE s.short_id='Split0001';
 SELECT directory.upsert_friend_link(id,'https://external.example.test/','external.example.test','ACTIVE') FROM directory.sites WHERE short_id='Split0000';
 `)
	require.NoError(t, err)
	preserved := map[string]string{}
	for _, table := range []string{"site_ownerships", "site_audits", "site_tags"} {
		var rows string
		require.NoError(t, f.pool.QueryRow(ctx, "SELECT jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)::text)::text FROM directory."+table+" t").Scan(&rows))
		preserved[table] = rows
	}
	_, err = f.provider.Up(ctx)
	require.NoError(t, err)
	for table, want := range preserved {
		schema := map[string]string{"site_ownerships": "site_relations", "site_audits": "site_review", "site_tags": "blog"}[table]
		var rows string
		require.NoError(t, f.pool.QueryRow(ctx, "SELECT jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)::text)::text FROM "+schema+"."+table+" t").Scan(&rows))
		require.JSONEq(t, want, rows, table)
	}
	var restricted bool
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT NOT has_table_privilege('api_runtime','site_review.profile_snapshots','UPDATE')
 AND NOT has_table_privilege('api_runtime','site_review.profile_snapshots','DELETE')
 AND NOT has_table_privilege('api_runtime','site_review.site_annotation_history','UPDATE')
 AND has_table_privilege('api_runtime','blog.blogs','SELECT')
 AND NOT EXISTS(SELECT FROM pg_views WHERE schemaname='directory')
 AND NOT EXISTS(SELECT FROM pg_constraint WHERE contype='f' AND NOT convalidated)`).Scan(&restricted))
	require.True(t, restricted)
	for status, id := range ids {
		var profile string
		var child bool
		require.NoError(t, f.pool.QueryRow(ctx, `SELECT (to_jsonb(s)||site_review.last_profile(s.id))::text,EXISTS(SELECT FROM blog.blogs WHERE id=s.id) FROM site_registry.sites s WHERE id=$1`, id).Scan(&profile, &child))
		var before, after map[string]any
		require.NoError(t, json.Unmarshal([]byte(profiles[status]), &before))
		require.NoError(t, json.Unmarshal([]byte(profile), &after))
		for _, field := range []string{"id", "short_id", "name", "summary", "scheme", "normalized_host", "base_path", "revision", "joined_at", "updated_at", "tag_cascade_id", "is_ai_operated", "blog_status"} {
			require.Equal(t, before[field], after[field], status+" "+field)
		}
		require.Equal(t, status == "BLOG", child)
		if status != "BLOG" {
			var count int
			require.NoError(t, f.pool.QueryRow(ctx, `SELECT count(*) FROM site_review.profile_snapshots WHERE site_id=$1`, id).Scan(&count))
			require.Positive(t, count)
			require.NotNil(t, after["non_blog_reference"])
		}
	}
	var edges int
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT count(*) FROM directory.list_recorded_friend_links($1)`, ids["BLOG"]).Scan(&edges))
	require.Equal(t, 1, edges)
	_, err = f.pool.Exec(ctx, `DELETE FROM blog.blogs WHERE id=$1`, ids["BLOG"])
	require.ErrorContains(t, err, "blog child and classification disagree")
	_, err = f.pool.Exec(ctx, `INSERT INTO blog.blogs SELECT $1,name,summary,tag_cascade_id,is_ai_operated FROM jsonb_populate_record(NULL::blog.blogs,site_review.last_profile($1))`, ids["HYBRID"])
	require.ErrorContains(t, err, "blog child and classification disagree")
}

func TestExistingParentPromotionAndRecoveryEligibility(t *testing.T) {
	db := newCredentialFixture(t)
	ctx := t.Context()
	fx := newOwnerWorkflowFixture(ctx, t, db.pool)
	siteaudit.RegisterAnnotationRoutes(db.router.API, siteaudit.NewRepository(db.pool), db.auth, credentialWebToken)
	for i, channel := range []string{"ACCOUNT_SUBMISSION", "OWNER_FRIEND_LINK"} {
		t.Run(channel, func(t *testing.T) {
			short := fmt.Sprintf("Promote%02d", i)
			host := fmt.Sprintf("promote-%d.example.test", i)
			id := insertSite(ctx, t, db.pool, short, "Original parent", host)
			input := fx.input
			input.Site.URL = "https://" + host + "/"
			input.Site.Feeds = nil
			input.Site.Resources = nil
			source := ""
			if channel == "OWNER_FRIEND_LINK" {
				source = "Owner0001"
			}
			submitted, err := fx.accounts.Submit(ctx, fx.user, source, channel, input)
			require.NoError(t, err)
			var child bool
			require.NoError(t, db.pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM blog.blogs WHERE id=$1)`, id).Scan(&child))
			require.False(t, child)
			var revision int64
			require.NoError(t, db.pool.QueryRow(ctx, `SELECT revision FROM site_registry.sites WHERE id=$1`, id).Scan(&revision))
			_, err = fx.audits.Review(ctx, fx.reviewer, siteaudit.ReviewInput{AuditID: submitted.AuditID, Decision: siteaudit.DecisionReject, ReviewerComment: "Revise submission", ExpectedSiteRevision: revision})
			require.NoError(t, err)
			require.NoError(t, db.pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM blog.blogs WHERE id=$1)`, id).Scan(&child))
			require.False(t, child)
			submitted, err = fx.accounts.Submit(ctx, fx.user, source, channel, input)
			require.NoError(t, err)
			_, err = fx.audits.Review(ctx, fx.reviewer, siteaudit.ReviewInput{AuditID: submitted.AuditID, Decision: siteaudit.DecisionApprove, ExpectedSiteRevision: revision})
			require.NoError(t, err)
			var actual string
			require.NoError(t, db.pool.QueryRow(ctx, `SELECT id::text FROM blog.blogs WHERE id=$1`, id).Scan(&actual))
			require.Equal(t, id.String(), actual)
			var actualShort string
			require.NoError(t, db.pool.QueryRow(ctx, `SELECT short_id FROM site_registry.sites WHERE id=$1`, id).Scan(&actualShort))
			require.Equal(t, short, actualShort)
		})
	}
	source := insertBlogSite(ctx, t, db.pool, "Recover01", "Source", "recover-source.example.test")
	target := insertBlogSite(ctx, t, db.pool, "Recover02", "Target", "recover-target.example.test")
	_, err := db.pool.Exec(ctx, `SELECT directory.upsert_friend_link($1,'https://recover-target.example.test/','recover-target.example.test','ACTIVE')`, source)
	require.NoError(t, err)
	_, err = db.pool.Exec(ctx, `UPDATE site_registry.sites SET blog_status='HYBRID' WHERE id=$1`, source)
	require.NoError(t, err)
	var snapshot string
	require.NoError(t, db.pool.QueryRow(ctx, `SELECT profile::text FROM site_review.profile_snapshots WHERE site_id=$1 ORDER BY captured_at DESC LIMIT 1`, source).Scan(&snapshot))
	read := func() siteaudit.AnnotationDetail {
		t.Helper()
		result := db.request(http.MethodGet, "/api/web/management/site-annotations/Recover01", "")
		require.Equal(t, http.StatusOK, result.Code, result.Body.String())
		var detail siteaudit.AnnotationDetail
		require.NoError(t, json.Unmarshal(result.Body.Bytes(), &detail))
		return detail
	}
	detail := read()
	require.Len(t, detail.NonBlogReference.Outgoing, 1)
	require.Len(t, detail.NonBlogReference.EligibleOutgoing, 1)
	require.Empty(t, detail.Outgoing)
	_, err = db.pool.Exec(ctx, `UPDATE site_registry.sites SET blog_status='NON_BLOG' WHERE id=$1`, target)
	require.NoError(t, err)
	detail = read()
	require.Len(t, detail.NonBlogReference.Outgoing, 1)
	require.Empty(t, detail.NonBlogReference.EligibleOutgoing)
	_, err = db.pool.Exec(ctx, `WITH parent AS (UPDATE site_registry.sites SET blog_status='BLOG' WHERE id=$1 RETURNING id,blog_status) INSERT INTO blog.blogs(id,name,summary,tag_cascade_id,is_ai_operated) SELECT p.id,b.name,b.summary,b.tag_cascade_id,b.is_ai_operated FROM parent p CROSS JOIN LATERAL jsonb_populate_record(NULL::blog.blogs,site_review.last_profile(p.id)) b WHERE p.blog_status='BLOG'`, source)
	require.NoError(t, err)
	_, err = db.pool.Exec(ctx, `SELECT directory.upsert_friend_link($1,'https://recover-target.example.test/','recover-target.example.test','ACTIVE')`, source)
	require.ErrorContains(t, err, "non-blog friend link endpoint")
	var retained string
	require.NoError(t, db.pool.QueryRow(ctx, `SELECT profile::text FROM site_review.profile_snapshots WHERE site_id=$1 ORDER BY captured_at DESC LIMIT 1`, source).Scan(&retained))
	require.Equal(t, snapshot, retained)
	_, err = db.pool.Exec(ctx, `UPDATE site_registry.sites SET non_blog_reference=jsonb_set(non_blog_reference,'{friends_reviewed}','true') WHERE id=$1`, source)
	require.NoError(t, err)
	_, err = db.pool.Exec(ctx, `UPDATE site_registry.sites SET blog_status='NON_BLOG' WHERE id=$1`, source)
	require.NoError(t, err)
	detail = read()
	require.Len(t, detail.NonBlogReference.Outgoing, 1)
	require.Empty(t, detail.NonBlogReference.EligibleOutgoing)
	var originalRetained bool
	require.NoError(t, db.pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM site_review.profile_snapshots WHERE site_id=$1 AND profile=$2::jsonb)`, source, snapshot).Scan(&originalRetained))
	require.True(t, originalRetained)
}

func TestConcurrentExistingParentPromotion(t *testing.T) {
	db := newCredentialFixture(t)
	ctx := t.Context()
	fx := newOwnerWorkflowFixture(ctx, t, db.pool)
	id := insertSite(ctx, t, db.pool, "Concur001", "Original", "concurrent.example.test")
	input := fx.input
	input.Site.URL = "https://concurrent.example.test/"
	input.Site.Feeds = nil
	input.Site.Resources = nil
	start := make(chan struct{})
	type attempt struct {
		result siteaudit.SubmissionResult
		err    error
	}
	results := make(chan attempt, 2)
	for range 2 {
		go func() {
			<-start
			result, err := fx.accounts.Submit(ctx, fx.user, "", "ACCOUNT_SUBMISSION", input)
			results <- attempt{result, err}
		}()
	}
	close(start)
	var winner siteaudit.SubmissionResult
	successes := 0
	for range 2 {
		a := <-results
		if a.err == nil {
			successes++
			winner = a.result
		}
	}
	require.Equal(t, 1, successes)
	var parents, children, pending int
	require.NoError(t, db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM site_registry.sites WHERE normalized_host='concurrent.example.test'),
 (SELECT count(*) FROM blog.blogs WHERE id=$1),(SELECT count(*) FROM site_review.site_audits WHERE site_id=$1 AND status='PENDING')`, id).Scan(&parents, &children, &pending))
	require.Equal(t, 1, parents)
	require.Zero(t, children)
	require.Equal(t, 1, pending)
	// A stale approval must leave the parent and pending audit unchanged.
	_, err := fx.audits.Review(ctx, fx.reviewer, siteaudit.ReviewInput{AuditID: winner.AuditID, Decision: siteaudit.DecisionApprove, ExpectedSiteRevision: 99})
	require.Error(t, err)
	require.NoError(t, db.pool.QueryRow(ctx, `SELECT count(*) FROM blog.blogs WHERE id=$1`, id).Scan(&children))
	require.Zero(t, children)
	assertSiteAuditStatus(t, ctx, db.pool, winner.AuditID, siteaudit.StatusPending)
	_, err = fx.audits.Review(ctx, fx.reviewer, siteaudit.ReviewInput{AuditID: winner.AuditID, Decision: siteaudit.DecisionApprove, ExpectedSiteRevision: 1})
	require.NoError(t, err)
	require.NoError(t, db.pool.QueryRow(ctx, `SELECT count(*) FROM blog.blogs WHERE id=$1`, id).Scan(&children))
	require.Equal(t, 1, children)
}
