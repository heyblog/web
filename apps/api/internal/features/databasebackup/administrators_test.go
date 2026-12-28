package databasebackup

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestClaimReviewConflictAcrossBackupSchemas(t *testing.T) {
	actor, source, other := uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, dataset := range []string{"directory.site_claims", "site_relations.site_claims"} {
		t.Run(dataset, func(t *testing.T) {
			a := adminInventory{actor: actor, selfReviews: map[string]bool{}}
			for _, row := range []string{
				fmt.Sprintf(`{"user_id":%q,"reviewed_by":null}`, actor),
				fmt.Sprintf(`{"user_id":null,"reviewed_by":%q}`, actor),
				fmt.Sprintf(`{"user_id":%q,"reviewed_by":%q}`, source, other),
			} {
				require.NoError(t, a.check(Header{}, dataset, []byte(row)))
			}
			require.Empty(t, a.selfReviews)
			row := fmt.Sprintf(`{"user_id":%q,"reviewed_by":%q}`, strings.ToUpper(source), actor)
			require.NoError(t, a.check(Header{}, dataset, []byte(row)))
			require.Equal(t, map[string]bool{source: true}, a.selfReviews)
		})
	}
}
