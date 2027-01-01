package notifications

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	notificationsevents "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/notifications/events"
	pbuserinfo "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/userinfo"
	pb "github.com/fivenet-app/fivenet/v2026/gen/go/proto/services/notifications"
	"github.com/fivenet-app/fivenet/v2026/internal/tests/nats"
	"github.com/fivenet-app/fivenet/v2026/pkg/grpc/auth"
	"github.com/fivenet-app/fivenet/v2026/pkg/utils/protoutils"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestUpdateAccountNotificationSettingsCommitsAccountScopedState(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	ctx, cancel := context.WithTimeout(
		auth.ContextWithUserInfo(t.Context(), &pbuserinfo.UserInfo{AccountId: 42, UserId: 7}),
		5*time.Second,
	)
	defer cancel()
	js := nats.NewServer(t, nats.ServerOptions{InProcess: true}).GetJS()
	_, err = js.CreateOrUpdateStream(
		ctx,
		jetstream.StreamConfig{
			Name:      "NOTIFI",
			Subjects:  []string{"notifi.>"},
			Retention: jetstream.InterestPolicy,
		},
	)
	require.NoError(t, err)
	consumer, err := js.CreateOrUpdateConsumer(
		ctx,
		"NOTIFI",
		jetstream.ConsumerConfig{
			FilterSubject: "notifi.account.42",
			AckPolicy:     jetstream.AckNonePolicy,
		},
	)
	require.NoError(t, err)
	messages, err := consumer.Messages()
	require.NoError(t, err)
	defer messages.Stop()
	mock.ExpectBegin()
	mock.ExpectExec("(?s)INSERT INTO fivenet_account_notification_settings.*").
		WithArgs(int64(42), true, 1, true, int64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("(?s)SELECT .*fivenet_account_notification_settings.*").
		WithArgs(int64(42), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"AccountNotificationSettings.browser_dnd", "AccountNotificationSettings.discord_dnd", "AccountNotificationSettings.discord_opt_in", "AccountNotificationSettings.revision"}).AddRow(true, true, true, 9))
	mock.ExpectCommit()
	s := &Server{db: db, js: js, logger: zap.NewNop()}
	response, err := s.UpdateAccountNotificationSettings(
		ctx,
		&pb.UpdateAccountNotificationSettingsRequest{BrowserDnd: new(true)},
	)
	require.NoError(t, err)
	require.True(t, response.GetSettings().GetBrowserDnd())
	require.True(t, response.GetSettings().GetDiscordDnd())
	require.Equal(t, int64(9), response.GetSettings().GetRevision())
	msg, err := messages.Next(jetstream.NextContext(ctx))
	require.NoError(t, err)
	var event notificationsevents.AccountEvent
	require.NoError(t, protoutils.UnmarshalPartialJSON(msg.Data(), &event))
	require.True(t, event.GetNotificationSettings().GetBrowserDnd())
	require.True(t, event.GetNotificationSettings().GetDiscordDnd())
	require.Equal(t, int64(9), event.GetNotificationSettings().GetRevision())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUpdateAccountNotificationSettingsRequiresValueAndAccount(t *testing.T) {
	t.Parallel()

	s := &Server{}
	_, err := s.UpdateAccountNotificationSettings(
		auth.ContextWithUserInfo(t.Context(), &pbuserinfo.UserInfo{AccountId: 42}),
		&pb.UpdateAccountNotificationSettingsRequest{},
	)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = s.UpdateAccountNotificationSettings(
		auth.ContextWithUserInfo(t.Context(), &pbuserinfo.UserInfo{}),
		&pb.UpdateAccountNotificationSettingsRequest{BrowserDnd: new(true)},
	)
	require.Equal(t, codes.Unauthenticated, status.Code(err))
}
