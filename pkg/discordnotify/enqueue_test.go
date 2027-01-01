package discordnotify

import (
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	pb "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/notifications"
	"github.com/stretchr/testify/require"
)

func TestEnqueueEligibleAndIneligible(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	require.NoError(
		t,
		Enqueue(
			t.Context(),
			db,
			&pb.Notification{Kind: pb.NotificationKind_NOTIFICATION_KIND_UNSPECIFIED},
			"discord",
		),
	)
	mock.ExpectExec("(?s)INSERT INTO fivenet_discord_notification_outbox.*fivenet_accounts_oauth2.*").
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(
		t,
		Enqueue(
			t.Context(),
			db,
			&pb.Notification{
				UserId:   3,
				Kind:     pb.NotificationKind_NOTIFICATION_KIND_MAILER_MESSAGE_RECEIVED,
				Category: pb.NotificationCategory_NOTIFICATION_CATEGORY_MAILER,
			},
			"discord",
		),
	)
	mock.ExpectExec("(?s)INSERT INTO fivenet_discord_notification_outbox.*").
		WillReturnError(errors.New("unavailable"))
	require.Error(
		t,
		Enqueue(
			t.Context(),
			db,
			&pb.Notification{
				UserId: 3,
				Kind:   pb.NotificationKind_NOTIFICATION_KIND_MAILER_MESSAGE_RECEIVED,
			},
			"discord",
		),
	)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestClaimEmptyQueue(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery("(?s)SELECT .*fivenet_discord_notification_outbox.*FOR UPDATE").
		WillReturnRows(sqlmock.NewRows([]string{"Delivery.id", "Delivery.account_id", "Delivery.user_id", "Delivery.discord_user_id", "Delivery.category", "Delivery.kind", "Delivery.attempts", "Delivery.expires_at", "Delivery.event_start", "Delivery.entity_id", "Delivery.occurrence_key"}))
	mock.ExpectRollback()
	item, err := Claim(t.Context(), db, time.Now())
	require.NoError(t, err)
	require.Nil(t, item)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestClaimLeasesOneItem(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	now := time.Now().UTC()
	expire := now.Add(time.Hour)
	mock.ExpectBegin()
	mock.ExpectQuery("(?s)SELECT .*fivenet_discord_notification_outbox.*FOR UPDATE").
		WillReturnRows(sqlmock.NewRows([]string{"Delivery.id", "Delivery.account_id", "Delivery.user_id", "Delivery.discord_user_id", "Delivery.category", "Delivery.kind", "Delivery.attempts", "Delivery.expires_at", "Delivery.event_start", "Delivery.entity_id", "Delivery.occurrence_key"}).AddRow(5, 8, 9, "123456789", 6, 12, 0, expire, nil, nil, nil))
	mock.ExpectExec("UPDATE fivenet_discord_notification_outbox").
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), 1, 5).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	item, err := Claim(t.Context(), db, now)
	require.NoError(t, err)
	require.NotNil(t, item)
	require.Equal(t, int64(5), item.ID)
	require.Equal(t, int32(1), item.Attempts)
	require.NotEmpty(t, item.Token)
	require.NoError(t, mock.ExpectationsWereMet())
}
