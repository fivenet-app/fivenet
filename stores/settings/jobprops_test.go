package settingsstore

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	jobsprops "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/jobs/props"
	"github.com/stretchr/testify/require"
)

func TestStoreSetJobPropsUpsertsProps(t *testing.T) {
	t.Parallel()

	store, mock := newTestStore(t)

	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO fivenet_job_props`) + `(?s).*` + regexp.QuoteMeta(`ON DUPLICATE KEY UPDATE`)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	require.NoError(t, store.SetJobProps(t.Context(), &jobsprops.JobProps{Job: "police"}))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestStoreDeleteJobPropsSoftDeletesRow(t *testing.T) {
	t.Parallel()

	store, mock := newTestStore(t)

	mock.ExpectExec(regexp.QuoteMeta(`UPDATE fivenet_job_props SET deleted_at = CURRENT_TIMESTAMP WHERE fivenet_job_props.job = ? LIMIT ?;`)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	require.NoError(t, store.DeleteJobProps(t.Context(), "police"))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestJobSettingsWritesUseSeparateColumns(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		want   []string
		forbid []string
		write  func(IStore) error
	}{
		{
			name:   "general",
			want:   []string{"livemap_marker_color", "quick_buttons", "radio_frequency"},
			forbid: []string{"discord_guild_id", "discord_sync_settings"},
			write:  func(s IStore) error { return s.SetJobProps(t.Context(), &jobsprops.JobProps{Job: "police"}) },
		},
		{
			name: "discord",
			want: []string{"discord_guild_id", "discord_sync_settings"},
			forbid: []string{
				"livemap_marker_color",
				"quick_buttons",
				"radio_frequency",
				"logo_file_id",
			},
			write: func(s IStore) error { return s.SetJobDiscordSettings(t.Context(), &jobsprops.JobProps{Job: "police"}) },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			matcher := sqlmock.QueryMatcherFunc(func(_, actual string) error {
				for _, col := range tc.want {
					if !strings.Contains(actual, col) {
						return fmt.Errorf("missing column %s in %s", col, actual)
					}
				}
				for _, col := range tc.forbid {
					if strings.Contains(actual, col) {
						return fmt.Errorf("unexpected column %s in %s", col, actual)
					}
				}
				return nil
			})
			db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(matcher))
			require.NoError(t, err)
			defer db.Close()
			mock.ExpectExec("write").WillReturnResult(sqlmock.NewResult(0, 1))
			require.NoError(t, tc.write(New(db)))
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
