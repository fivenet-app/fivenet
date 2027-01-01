package mailer

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/notifications"
	"github.com/fivenet-app/fivenet/v2026/pkg/access"
	"github.com/fivenet-app/fivenet/v2026/pkg/notifi"
	"github.com/go-jet/jet/v2/qrm"
	"github.com/stretchr/testify/require"
)

type captureMailNotifications struct {
	notifi.INotifi

	items []*notifications.Notification
}

func (c *captureMailNotifications) PrepareUserNotification(
	_ context.Context,
	_ qrm.DB,
	n *notifications.Notification,
) (func(context.Context) error, error) {
	c.items = append(c.items, n)
	return func(context.Context) error { return nil }, nil
}

func TestPrepareMessageNotificationsDeduplicatesAndChecksAccess(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	sink := &captureMailNotifications{}
	s := &Server{access: access.NewMailerEmailsSubjectObjectAccess(db), notif: sink}
	candidates := func(id int64, rows *sqlmock.Rows) {
		query, _ := mailNotificationCandidatesStatement(id, 50, "sender@example.test").Sql()
		mock.ExpectQuery(regexp.QuoteMeta(query)).WillReturnRows(rows)
	}
	// Actor 1 is skipped. User 2 is denied on mailbox 10, but allowed on 20.
	candidates(
		10,
		sqlmock.NewRows([]string{"user_id", "job", "job_grade"}).
			AddRow(1, "police", 1).
			AddRow(2, "police", 1),
	)
	mock.ExpectQuery("(?s).*fivenet_mailer_emails.*").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	candidates(
		20,
		sqlmock.NewRows([]string{"user_id", "job", "job_grade"}).
			AddRow(2, "police", 1).
			AddRow(3, "police", 1),
	)
	mock.ExpectQuery("(?s).*fivenet_mailer_emails.*").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(20))
	mock.ExpectQuery("(?s).*fivenet_mailer_emails.*").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(20))
	candidates(
		30,
		sqlmock.NewRows([]string{"user_id", "job", "job_grade"}).
			AddRow(2, "police", 1).
			AddRow(3, "police", 1),
	)
	publishers, err := s.prepareMessageNotifications(
		t.Context(),
		db,
		1,
		60,
		50,
		"sender@example.test",
		[]int64{30, 20, 10},
	)
	require.NoError(t, err)
	require.Len(t, publishers, 2)
	require.Len(t, sink.items, 2)
	require.Equal(t, int32(2), sink.items[0].GetUserId())
	require.Equal(t, int32(3), sink.items[1].GetUserId())
	require.Equal(t, "/mail?email=20&thread=50", sink.items[0].GetData().GetLink().GetTo())
	require.Equal(
		t,
		notifications.NotificationKind_NOTIFICATION_KIND_MAILER_MESSAGE_RECEIVED,
		sink.items[0].GetKind(),
	)
	require.NoError(t, mock.ExpectationsWereMet())
}
