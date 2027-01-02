//go:build integration

package integration_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"heyblog-api/internal/features/publicview"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

func TestHomeRecentBlogsUsesDecisionOrderAndCurrentVisibility(t *testing.T) {
	ctx := t.Context()
	fixture := newAuditMigrationFixture(t)
	_, err := fixture.provider.Up(ctx)
	require.NoError(t, err)
	pool := fixture.pool
	service := publicview.New(dbgen.New(pool), nil)
	empty, err := service.HomeRecentBlogs(ctx)
	require.NoError(t, err)
	require.Equal(t, publicview.HomeRecentBlogs{RecentBlogs: []publicview.RecentBlog{}}, empty)

	for i := range 13 {
		insertBlogSite(ctx, t, pool, fmt.Sprintf("H%08d", i), fmt.Sprintf("Blog %d", i), fmt.Sprintf("blog%d.example", i))
	}
	var actor string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO identity.users(email,username,display_name,role)
      VALUES ('recent@example.test','recent_admin','Reviewer','SYS_ADMIN') RETURNING id::text`).Scan(&actor))
	// Blog 0 has no approval. Blog 1 has two. The newest CREATE will later become hidden.
	_, err = pool.Exec(ctx, `WITH events (seq, blog, action, status) AS (
        SELECT i - 13, i, 'CREATE', 'APPROVED' FROM generate_series(9, 12) AS i
        UNION ALL SELECT i, i, 'CREATE', 'APPROVED' FROM generate_series(1, 7) AS i
        UNION ALL VALUES (8,1,'CREATE','APPROVED'),(9,8,'CREATE','APPROVED'),
          (10,7,'DELETE','APPROVED'),(11,7,'RESTORE','APPROVED'),
          (12,6,'UPDATE','APPROVED'),(13,5,'UPDATE','APPROVED'),(14,4,'UPDATE','REJECTED'),(15,0,'CREATE','REJECTED')
    )
    INSERT INTO site_review.site_audits
      (lookup_secret_hash,action,status,site_id,base_revision,base_snapshot,proposed_snapshot,final_snapshot,
       request_reason,reviewed_by,reviewed_at,created_at,reviewer_comment)
    SELECT sha256(seq::text::bytea),action,events.status,CASE WHEN seq<>15 THEN s.id END,CASE WHEN action<>'CREATE' THEN 1 END,
        CASE WHEN action<>'CREATE' THEN jsonb_build_object('normalized_host',s.normalized_host) END, jsonb_build_object('normalized_host',CASE seq WHEN 14 THEN 'rejected.net' WHEN 15 THEN 'private.com' ELSE s.normalized_host END),CASE WHEN events.status='APPROVED' THEN '{"name":"old"}'::jsonb END,
        'private request',$1,'2026-02-01'::timestamptz + seq * interval '1 minute',
        '2026-01-31'::timestamptz - seq * interval '1 minute','private comment'
      FROM events JOIN site_registry.sites s ON s.short_id='H' || lpad(blog::text, 8, '0')`, actor)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE site_registry.sites SET visibility='HIDDEN',visibility_reason='test' WHERE short_id='H00000008'`)
	require.NoError(t, err)

	view, err := service.HomeRecentBlogs(ctx)
	require.NoError(t, err)
	require.Len(t, view.RecentBlogs, 10)
	for i, n := range []int{1, 7, 6, 5, 4, 3, 2, 12, 11, 10} {
		blog := view.RecentBlogs[i]
		require.Equal(t, fmt.Sprintf("H%08d", n), blog.ShortID)
		require.Equal(t, fmt.Sprintf("Blog %d", n), blog.Name)
		require.Equal(t, fmt.Sprintf("blog%d.example", n), blog.Host)
	}
	require.True(t, view.RecentBlogs[0].ApprovedAt.Equal(time.Date(2026, 2, 1, 0, 8, 0, 0, time.UTC)))

	queries := dbgen.New(pool)
	counts, err := queries.CountVisibleSites(ctx)
	require.NoError(t, err)
	require.Zero(t, counts.VerifiedSiteCount)
	_, err = pool.Exec(ctx, `INSERT INTO site_relations.site_ownerships(site_id,user_id,address)
 SELECT id,$1,scheme||'://'||normalized_host||base_path FROM site_registry.sites WHERE short_id IN ('H00000001','H00000002','H00000008')`, actor)
	require.NoError(t, err)
	counts, err = queries.CountVisibleSites(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 2, counts.VerifiedSiteCount)
	_, err = pool.Exec(ctx, `DELETE FROM site_relations.site_ownerships WHERE user_id=$1`, actor)
	require.NoError(t, err)
	counts, err = queries.CountVisibleSites(ctx)
	require.NoError(t, err)
	require.Zero(t, counts.VerifiedSiteCount)
}
