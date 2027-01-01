//go:build integration

package integration_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"heyblog-api/internal/features/siteaudit"
	"heyblog-api/internal/features/sitemanagement"
)

func TestSiteControls(t *testing.T) {
	ctx := t.Context()
	db := newCredentialFixture(t)
	fx := newOwnerWorkflowFixture(ctx, t, db.pool)
	repo := siteaudit.NewRepository(db.pool)
	const id = "Owner0001"
	site, err := fx.accounts.Site(ctx, fx.user, id)
	require.NoError(t, err)
	command := siteaudit.ManagementInput{ExpectedRevision: site.Revision, Reason: "移除站点"}
	_, err = repo.Manage(ctx, fx.reviewer, id, siteaudit.ActionDelete, "", command)
	assertSiteAuditServiceError(t, err, "site_owned", 409)
	input := siteaudit.SubmissionInput{Reason: "关闭博客"}
	_, err = fx.audits.Submit(ctx, siteaudit.ActionDelete, id, input)
	assertSiteAuditServiceError(t, err, "site_owned", 409)
	approve := func(submission siteaudit.SubmissionResult, revision int64) {
		t.Helper()
		_, err := fx.audits.Review(ctx, fx.reviewer, siteaudit.ReviewInput{AuditID: submission.AuditID, Decision: siteaudit.DecisionApprove, ExpectedSiteRevision: revision})
		require.NoError(t, err)
	}
	removal, err := fx.accounts.Submit(ctx, fx.user, id, "OWNER_DELETE", input)
	require.NoError(t, err)
	approve(removal, site.Revision)
	site, err = fx.accounts.Site(ctx, fx.user, id)
	require.NoError(t, err)
	require.True(t, site.Former)
	require.False(t, site.Owned)
	restore, err := fx.accounts.Submit(ctx, fx.user, id, "FORMER_OWNER_RESTORE", input)
	require.NoError(t, err)
	approve(restore, site.Revision)
	_, err = fx.accounts.Site(ctx, fx.user, id)
	require.Error(t, err)
	detail, err := repo.ManagedSite(ctx, fx.reviewer, id)
	require.NoError(t, err)
	require.False(t, detail.Owned)
	command.ExpectedRevision = detail.Site.Revision
	detail, err = repo.Manage(ctx, fx.reviewer, id, siteaudit.ActionDelete, "", command)
	require.NoError(t, err)
	require.Equal(t, "REMOVED", detail.Site.Visibility)
	_, err = fx.accounts.Site(ctx, fx.user, id)
	require.Error(t, err, "a later removal without ownership cannot reuse the first cycle")
	proposal := fx.input
	proposal.Site.URL = "https://owner-source.example.test/"
	proposal.Relist = true
	proposal.Site.Feeds = []siteaudit.FeedInput{{Name: "RSS", URL: proposal.Site.URL + "feed", Format: "RSS", IsDefault: true}}
	proposal.Site.Resources = []siteaudit.ResourceInput{{Kind: "SITEMAP", URL: proposal.Site.URL + "sitemap.xml"}}
	relist, err := fx.audits.Submit(ctx, siteaudit.ActionCreate, "", proposal)
	require.NoError(t, err)
	approve(relist, detail.Site.Revision)
	listed, err := fx.audits.Query(ctx, relist.LookupToken)
	require.NoError(t, err)
	require.Equal(t, id, listed.ShortID)
	detail, err = repo.ManagedSite(ctx, fx.reviewer, id)
	require.NoError(t, err)
	require.Equal(t, "VISIBLE", detail.Site.Visibility)
	require.False(t, detail.Owned)
	prior := detail.Site.Name
	command.ExpectedRevision = detail.Site.Revision
	command.Site = &proposal.Site
	command.Site.Name = "Changed"
	ai := true
	command.Site.IsAIOperated = &ai
	command.Site.Feeds = []siteaudit.FeedInput{{Name: "Atom", URL: proposal.Site.URL + "atom.xml", Format: "ATOM", IsDefault: true}}
	command.Site.Resources = []siteaudit.ResourceInput{{Kind: "LINK_PAGE", URL: proposal.Site.URL}}
	detail, err = repo.Manage(ctx, fx.reviewer, id, siteaudit.ActionUpdate, "", command)
	require.NoError(t, err)
	require.Equal(t, "Changed", detail.Site.Name)
	require.Equal(t, &ai, detail.Site.IsAIOperated)
	require.Equal(t, "Atom", detail.Site.Feeds[0].Name)
	history, err := repo.SiteHistory(ctx, fx.reviewer, id)
	require.NoError(t, err)
	require.True(t, history.Items[0].CanRevert)
	require.Equal(t, "Owner reviewer", history.Items[0].ActorName)
	require.Equal(t, "owner_reviewer", history.Items[0].ActorUsername)
	_, err = repo.Manage(ctx, fx.reviewer, id, "", history.Items[0].ID, command)
	require.Error(t, err)
	command.ExpectedRevision = detail.Site.Revision
	_, err = repo.Manage(ctx, fx.reviewer, id, "", history.Items[0].ID, command)
	require.NoError(t, err)
	detail, err = repo.ManagedSite(ctx, fx.reviewer, id)
	require.NoError(t, err)
	reverted, err := repo.SiteHistory(ctx, fx.reviewer, id)
	require.NoError(t, err)
	require.Equal(t, history.Items[0].Revision, reverted.Items[0].OriginalRevision)
	require.Equal(t, prior, detail.Site.Name)
	require.False(t, *detail.Site.IsAIOperated)
	require.Equal(t, "RSS", detail.Site.Feeds[0].Name)
	require.Equal(t, "SITEMAP", detail.Site.Resources[0].Kind)
	input.Contact = siteaudit.ContactInput{Name: "Visitor", Email: "visitor@example.test", NotifyByEmail: true}
	pending, err := fx.audits.Submit(ctx, siteaudit.ActionDelete, id, input)
	require.NoError(t, err)
	command.ExpectedRevision = detail.Site.Revision
	_, err = repo.Manage(ctx, fx.reviewer, id, siteaudit.ActionDelete, "", command)
	assertSiteAuditServiceError(t, err, "submission_pending", 409)
	_, err = db.pool.Exec(ctx, "INSERT INTO site_relations.site_ownerships(site_id,user_id,address) VALUES($1,$2,$3)", fx.siteID, fx.user.ID, proposal.Site.URL)
	require.NoError(t, err)
	receipt, err := fx.audits.Query(ctx, pending.LookupToken)
	require.NoError(t, err)
	require.Equal(t, "CLOSED", string(receipt.Status))
	var notified bool
	require.NoError(t, db.pool.QueryRow(ctx, "SELECT EXISTS(SELECT FROM runtime_cache.closed_audit_notices WHERE audit_id=$1)", pending.AuditID).Scan(&notified))
	require.True(t, notified)
	require.NotEmpty(t, receipt.ReviewerComment)
	claims := sitemanagement.NewService(sitemanagement.NewRepository(db.pool), nil, publishedProof{})
	owner, err := claims.CurrentOwner(ctx, fx.user, id)
	require.NoError(t, err)
	revoke := sitemanagement.OwnershipInput{OwnershipID: owner.ID, Revision: owner.Revision, Reason: "核实站长", Evidence: "原证据失效"}
	require.NoError(t, claims.Revoke(ctx, fx.reviewer, id, revoke))
	history, err = repo.SiteHistory(ctx, fx.reviewer, id)
	require.NoError(t, err)
	require.True(t, history.Items[0].CanRevert)
	command.ExpectedRevision = history.Revision
	command.Evidence = "已独立复核"
	_, err = repo.Manage(ctx, fx.reviewer, id, "", history.Items[0].ID, command)
	require.NoError(t, err)
	reinstated, err := claims.CurrentOwner(ctx, fx.user, id)
	require.NoError(t, err)
	require.NotEqual(t, owner.ID, reinstated.ID)

	_, err = fx.accounts.Submit(ctx, fx.user, id, "OWNER_DELETE", input)
	require.NoError(t, err)
}

func TestPendingSourceProtectsFriendWrites(t *testing.T) {
	ctx := t.Context()
	db := newCredentialFixture(t)
	fx := newOwnerWorkflowFixture(ctx, t, db.pool)
	const id = "Owner0001"
	fx.input.Contact.NotifyByEmail = true
	recommendation, err := fx.accounts.Submit(ctx, fx.user, id, "OWNER_FRIEND_LINK", fx.input)
	require.NoError(t, err)
	_, err = db.pool.Exec(ctx, `INSERT INTO site_relations.site_ownerships(site_id,user_id,address)
 SELECT id,$1,'https://owner-friend.example.test/' FROM site_registry.sites WHERE short_id='Friend001'`, fx.user.ID)
	require.NoError(t, err)
	shared, err := fx.accounts.Submit(ctx, fx.user, "Friend001", "OWNER_FRIEND_LINK", fx.input)
	require.NoError(t, err)
	require.Equal(t, recommendation.AuditID, shared.AuditID)
	removal, err := fx.accounts.Submit(ctx, fx.user, id, "OWNER_DELETE", siteaudit.SubmissionInput{Reason: "closing"})
	require.NoError(t, err)
	assertSiteAuditServiceError(t, fx.accounts.SetFriend(ctx, fx.user, id, "Friend001", true), "submission_pending", 409)
	assertSiteAuditServiceError(t, fx.accounts.RemoveFriend(ctx, fx.user, id, "owner-friend.example.test"), "submission_pending", 409)
	_, err = fx.accounts.Submit(ctx, fx.user, id, "OWNER_FRIEND_LINK", fx.input)
	assertSiteAuditServiceError(t, err, "submission_pending", 409)
	_, err = fx.audits.Review(ctx, fx.reviewer, siteaudit.ReviewInput{AuditID: recommendation.AuditID, Decision: siteaudit.DecisionApprove})
	require.NoError(t, err)
	pending, err := fx.accounts.Friends(ctx, fx.user, id)
	require.NoError(t, err)
	require.False(t, pending.CanEdit)
	require.Empty(t, pending.Items)
	require.Len(t, pending.Pending, 1)
	require.Equal(t, "DEFERRED", pending.Pending[0].Status)
	other, err := fx.accounts.Friends(ctx, fx.user, "Friend001")
	require.NoError(t, err)
	require.Len(t, other.Items, 1)
	require.Equal(t, "APPLIED", other.Pending[0].Status)
	_, err = fx.audits.Review(ctx, fx.reviewer, siteaudit.ReviewInput{AuditID: removal.AuditID, Decision: siteaudit.DecisionReject, ReviewerComment: "keep"})
	require.NoError(t, err)
	var applied bool
	require.NoError(t, db.pool.QueryRow(ctx, "select directory.resume_friend_request()").Scan(&applied))
	require.True(t, applied)
	require.NoError(t, db.pool.QueryRow(ctx, "select directory.resume_friend_request()").Scan(&applied))
	require.False(t, applied)
	friends, err := fx.accounts.Friends(ctx, fx.user, id)
	require.NoError(t, err)
	require.Len(t, friends.Items, 1)
	require.True(t, friends.CanEdit)
	require.Equal(t, "APPLIED", friends.Pending[0].Status)
	var queued int
	require.NoError(t, db.pool.QueryRow(ctx, "SELECT count(*) FROM runtime_cache.friend_link_notices WHERE request_id=$1", recommendation.RequestID).Scan(&queued))
	require.Equal(t, 1, queued)
}

func TestLegacySiteControlMigration(t *testing.T) {
	ctx := t.Context()
	f := newAuditMigrationFixture(t)
	_, err := f.provider.UpTo(ctx, 30)
	require.NoError(t, err)
	_, err = f.admin.Exec(ctx, `
 LOAD 'age'; SET search_path=ag_catalog,public;
 INSERT INTO identity.users(username,display_name,email) VALUES('former_owner','Former','former@example.test');
 INSERT INTO directory.sites(short_id,name,normalized_host,blog_status,visibility,visibility_reason)
 VALUES('Legacy001','Legacy','legacy.example.test','BLOG','REMOVED','offline');
 INSERT INTO directory.site_ownership_events(site_id,user_id,action,reason)
 SELECT s.id,u.id,'REVOKED','manual' FROM directory.sites s,identity.users u WHERE u.username='former_owner';
 INSERT INTO directory.site_claims(site_id,user_id,address,method,evidence)
 SELECT s.id,u.id,'https://legacy.example.test/','MANUAL','proof' FROM directory.sites s,identity.users u WHERE u.username='former_owner';`)
	require.NoError(t, err)
	_, err = f.provider.Up(ctx)
	require.NoError(t, err)
	_, err = f.admin.Exec(ctx, "SELECT directory.reconcile_site_control()")
	require.NoError(t, err)
	var valid bool
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT s.removal_cycle IS NOT NULL AND directory.former_site_owner(s.id) IS NULL
 AND (SELECT count(*) FROM site_relations.site_ownership_events WHERE site_id=s.id)=1
 AND EXISTS(SELECT FROM site_relations.site_claims WHERE site_id=s.id AND status='CANCELLED')
 FROM site_registry.sites s WHERE short_id='Legacy001'`).Scan(&valid))
	require.True(t, valid)

	_, err = f.admin.Exec(ctx, `INSERT INTO site_review.site_changes(site_id,kind,reason,site_revision,after_state,reverts)
 SELECT id,'REVERT','orphan',revision,'{}',uuidv7() FROM site_registry.sites WHERE short_id='Legacy001'`)
	require.NoError(t, err)
	_, err = f.admin.Exec(ctx, "SELECT directory.reconcile_site_control()")
	require.ErrorContains(t, err, "invalid site change compensation")
}
