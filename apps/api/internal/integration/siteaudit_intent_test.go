//go:build integration

package integration_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"heyblog-api/internal/features/siteaudit"
)

func TestRelistIntentAcrossAuditViews(t *testing.T) {
	ctx := t.Context()
	db := newCredentialFixture(t)
	fx := newOwnerWorkflowFixture(ctx, t, db.pool)
	const id = "Friend001"
	current, err := fx.audits.ResolveSite(ctx, id)
	require.NoError(t, err)
	removal, err := fx.audits.Submit(ctx, siteaudit.ActionDelete, id, siteaudit.SubmissionInput{Reason: "暂时下架"})
	require.NoError(t, err)
	removed, err := fx.audits.Review(ctx, fx.reviewer, siteaudit.ReviewInput{AuditID: removal.AuditID, Decision: siteaudit.DecisionApprove, ExpectedSiteRevision: current.Revision})
	require.NoError(t, err)
	proposal := fx.input
	proposal.Site.URL = "https://owner-friend.example.test/"
	proposal.Site.Feeds = []siteaudit.FeedInput{{Name: "RSS", URL: proposal.Site.URL + "feed", Format: "RSS", IsDefault: true}}
	proposal.Site.Resources = []siteaudit.ResourceInput{{Kind: "SITEMAP", URL: proposal.Site.URL + "sitemap.xml"}}
	proposal.Relist = true
	anonymous, err := fx.audits.Submit(ctx, siteaudit.ActionCreate, "", proposal)
	require.NoError(t, err)
	require.Equal(t, siteaudit.IntentRelist, anonymous.Intent)
	public, err := fx.audits.Query(ctx, anonymous.LookupToken)
	require.NoError(t, err)
	require.Equal(t, siteaudit.IntentRelist, public.Intent)
	require.Equal(t, siteaudit.ActionCreate, public.Action)
	require.Empty(t, public.ShortID)
	_, err = fx.audits.Review(ctx, fx.reviewer, siteaudit.ReviewInput{AuditID: anonymous.AuditID, Decision: siteaudit.DecisionReject, ReviewerComment: "请补充说明", ExpectedSiteRevision: removed.FinalSnapshot.Revision})
	require.NoError(t, err)

	proposal.Contact.NotifyByEmail = true
	submitted, err := fx.accounts.Submit(ctx, fx.user, "", "ACCOUNT_SUBMISSION", proposal)
	require.NoError(t, err)
	require.Equal(t, siteaudit.IntentRelist, submitted.Intent)
	personal, err := fx.accounts.Submission(ctx, fx.user, submitted.AuditID)
	require.NoError(t, err)
	require.Equal(t, siteaudit.IntentRelist, personal.Intent)
	require.Equal(t, siteaudit.ActionCreate, personal.Action)
	require.Empty(t, personal.BaseSnapshot.ShortID)
	submissions, err := fx.accounts.Submissions(ctx, fx.user, 1)
	require.NoError(t, err)
	require.Len(t, submissions.Items, 1)
	require.Equal(t, siteaudit.IntentRelist, submissions.Items[0].Intent)
	sites, err := fx.audits.ListManagedSites(ctx, id, "", 1, 20)
	require.NoError(t, err)
	require.Len(t, sites.Items, 1)
	require.NotNil(t, sites.Items[0].PendingAudit)
	require.Equal(t, siteaudit.IntentRelist, sites.Items[0].PendingAudit.Intent)
	pending := siteaudit.StatusPending
	page, err := fx.audits.ListAudits(ctx, &pending, nil, siteaudit.IntentRelist, 1, 1)
	require.NoError(t, err)
	require.EqualValues(t, 1, page.TotalItems)
	require.Len(t, page.Items, 1)
	require.Equal(t, submitted.AuditID, page.Items[0].ID)
	require.Equal(t, siteaudit.ActionUpdate, page.Items[0].Action)
	require.Equal(t, siteaudit.IntentRelist, page.Items[0].Intent)
	updates, err := fx.audits.ListAudits(ctx, &pending, nil, "UPDATE", 1, 20)
	require.NoError(t, err)
	require.Zero(t, updates.TotalItems)
	require.Empty(t, updates.Items)
	approved, err := fx.audits.Review(ctx, fx.reviewer, siteaudit.ReviewInput{AuditID: submitted.AuditID, Decision: siteaudit.DecisionApprove, ExpectedSiteRevision: removed.FinalSnapshot.Revision})
	require.NoError(t, err)
	require.Equal(t, siteaudit.IntentRelist, approved.Intent)
	require.NotEmpty(t, fx.mail.messages)
	require.Contains(t, fx.mail.messages[len(fx.mail.messages)-1].Text, "重新收录")
	history, err := fx.audits.ListAudits(ctx, nil, nil, siteaudit.IntentRelist, 2, 1)
	require.NoError(t, err)
	require.EqualValues(t, 2, history.TotalItems)
	require.Len(t, history.Items, 1)
	require.Equal(t, anonymous.AuditID, history.Items[0].ID)
}
