package siteaudit

import (
	"encoding/json"
	"testing"

	dbgen "heyblog-api/internal/infrastructure/database/gen"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/require"
)

func TestAuditResponsesHideNotificationAddress(t *testing.T) {
	t.Parallel()
	id := pgtype.UUID{Valid: true}
	email := "owner@example.test"
	detail, err := auditFromRow(dbgen.SiteReviewSiteAudit{ID: id, SubmitterEmail: &email, NotifyByEmail: true})
	require.NoError(t, err)
	require.Equal(t, email, detail.SubmitterEmail, "decision notifications require the original recipient")
	item, err := mapAuditListItem(dbgen.ListSiteAuditsForManagementRow{ID: id, SubmitterEmail: &email})
	require.NoError(t, err)
	for _, response := range []any{detail, item} {
		data, err := json.Marshal(response)
		require.NoError(t, err)
		require.NotContains(t, string(data), email)
		require.Contains(t, string(data), `"submitter_email":"o***@example.test"`)
	}
}
