package repository

import (
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestTranslationSchedulerCredentials(t *testing.T) {
	credentials := map[string]any{
		"translation_targets":   map[string]any{"demo": "en"},
		"translation_max_chars": 1200,
	}
	require.Equal(t, credentials, filterSchedulerCredentials(credentials))
}

func TestTranslationAccountFilters(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	repo := newAccountRepositoryWithSQL(client, db, nil)
	for _, tc := range []struct{ filter, op string }{{service.AccountListPlatformAI, "NOT IN"}, {service.AccountListPlatformTranslation, "IN"}} {
		mock.ExpectQuery(`SELECT .*"platform" `+tc.op+` .*`).WithArgs("google", "deepl").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
		ids, err := repo.ListAccountIDsWithFilters(t.Context(), tc.filter, "", "", "", 0, "")
		require.NoError(t, err)
		require.Equal(t, []int64{7}, ids)
	}
	require.NoError(t, mock.ExpectationsWereMet())
}
