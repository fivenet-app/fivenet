package accountnotifications

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestSettingsDefaultsAndStoredValues(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	cols := []string{
		"AccountNotificationSettings.browser_dnd",
		"AccountNotificationSettings.discord_dnd",
		"AccountNotificationSettings.discord_opt_in",
		"AccountNotificationSettings.revision",
	}
	mock.ExpectQuery("(?s)SELECT .*fivenet_account_notification_settings.*").
		WithArgs(int64(7), int64(1)).
		WillReturnRows(sqlmock.NewRows(cols))
	defaults, err := Get(t.Context(), db, 7)
	require.NoError(t, err)
	require.False(t, defaults.GetBrowserDnd())
	require.False(t, defaults.GetDiscordDnd())
	require.False(t, defaults.GetDiscordOptIn())
	require.Zero(t, defaults.GetRevision())
	mock.ExpectQuery("(?s)SELECT .*fivenet_account_notification_settings.*").
		WithArgs(int64(7), int64(1)).
		WillReturnRows(sqlmock.NewRows(cols).AddRow(true, true, true, 12))
	value, err := Get(t.Context(), db, 7)
	require.NoError(t, err)
	require.True(t, value.GetBrowserDnd())
	require.True(t, value.GetDiscordDnd())
	require.True(t, value.GetDiscordOptIn())
	require.Equal(t, int64(12), value.GetRevision())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSetBrowserDNDUpdatesRevision(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectExec("(?s)INSERT INTO fivenet_account_notification_settings.*ON DUPLICATE KEY UPDATE.*browser_dnd.*revision").
		WithArgs(int64(7), true, 1, true, int64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, SetBrowserDND(t.Context(), db, 7, true))
	require.NoError(t, mock.ExpectationsWereMet())
}
