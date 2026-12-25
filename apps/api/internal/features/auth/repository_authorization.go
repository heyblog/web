package auth

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

func userPermissions(ctx context.Context, queries *dbgen.Queries, id pgtype.UUID) ([]Permission, error) {
	rows, err := queries.ListUserManagementPermissions(ctx, id)
	if err != nil {
		return nil, err
	}
	result := make([]Permission, len(rows))
	for index, key := range rows {
		result[index] = Permission(key)
	}
	return result, nil
}
