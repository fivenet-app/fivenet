package discordnotify

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestResolveSettingsLinkedAccount(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery("(?s)SELECT .*fivenet_accounts_oauth2.*").
		WillReturnRows(sqlmock.NewRows([]string{"Settings.account_id", "Settings.enabled", "Settings.dnd"}).AddRow(8, true, false))
	got, err := ResolveSettings(t.Context(), db, "discord", "123")
	require.NoError(t, err)
	require.Equal(t, &Settings{AccountID: 8, Enabled: true}, got)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestPauseCancelsPending(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectExec("INSERT INTO fivenet_account_notification_settings").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE fivenet_discord_notification_outbox").
		WithArgs("skipped", nil, nil, "disabled or paused", int64(8), "pending").
		WillReturnResult(sqlmock.NewResult(0, 2))
	require.NoError(t, SetControl(t.Context(), db, 8, "dnd", true))
	require.NoError(t, CancelPending(t.Context(), db, 8))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestResolveSettingsUnlinked(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery("(?s)SELECT .*fivenet_accounts_oauth2.*").
		WillReturnRows(sqlmock.NewRows([]string{"Settings.account_id", "Settings.enabled", "Settings.dnd"}))
	_, err = ResolveSettings(t.Context(), db, "discord", "123")
	require.ErrorIs(t, err, ErrNotLinked)
	require.NoError(t, mock.ExpectationsWereMet())
}
