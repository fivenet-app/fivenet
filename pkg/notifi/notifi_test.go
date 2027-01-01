package notifi

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/common"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/notifications"
	notificationsevents "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/notifications/events"
	natstest "github.com/fivenet-app/fivenet/v2026/internal/tests/nats"
	"github.com/fivenet-app/fivenet/v2026/pkg/utils/protoutils"
	notificationsstore "github.com/fivenet-app/fivenet/v2026/stores/notifications"
	"github.com/go-jet/jet/v2/qrm"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type notificationStoreStub struct {
	delivery *notifications.NotificationDelivery
}

type recordingPreferenceStore struct {
	notificationStoreStub

	category notifications.NotificationCategory
	kind     notifications.NotificationKind
}

func (s *recordingPreferenceStore) ResolveDelivery(
	_ context.Context,
	_ int32,
	category notifications.NotificationCategory,
	kind notifications.NotificationKind,
	_ ...qrm.DB,
) (*notifications.NotificationDelivery, error) {
	s.category = category
	s.kind = kind
	return s.delivery, nil
}

func (s notificationStoreStub) Count(context.Context, notificationsstore.ListQuery) (int64, error) {
	return 0, nil
}

func (s notificationStoreStub) List(
	context.Context,
	notificationsstore.ListQuery,
) ([]*notifications.Notification, error) {
	return nil, nil
}

func (s notificationStoreStub) MarkNotifications(
	context.Context,
	notificationsstore.MarkQuery,
) (int64, error) {
	return 0, nil
}

func (s notificationStoreStub) UpdateNotificationState(
	context.Context,
	notificationsstore.StateQuery,
) (int64, error) {
	return 0, nil
}

func (s notificationStoreStub) CountUnread(context.Context, int32) (int64, error) {
	return 0, nil
}

func (s notificationStoreStub) ListPreferences(
	context.Context,
	int32,
) ([]*notifications.NotificationPreference, error) {
	return nil, nil
}

func (s notificationStoreStub) UpsertPreference(
	context.Context,
	int32,
	*notifications.NotificationPreference,
) error {
	return nil
}

func (s notificationStoreStub) DeletePreference(
	context.Context,
	int32,
	notifications.NotificationCategory,
	notifications.NotificationKind,
) error {
	return nil
}

func (s notificationStoreStub) ResolveDelivery(
	context.Context,
	int32,
	notifications.NotificationCategory,
	notifications.NotificationKind,
	...qrm.DB,
) (*notifications.NotificationDelivery, error) {
	return s.delivery, nil
}

func TestNoopPublish(t *testing.T) {
	t.Parallel()

	require.NoError(t, noopPublish(t.Context()))
}

func TestNewUserNotification(t *testing.T) {
	t.Parallel()

	actorID := int32(4)
	entityType := "documents.document"
	entityID := int64(9)
	notification := NewUserNotification(UserNotificationParams{
		UserID:      3,
		Type:        notifications.NotificationType_NOTIFICATION_TYPE_WARNING,
		Category:    notifications.NotificationCategory_NOTIFICATION_CATEGORY_DOCUMENT,
		Kind:        notifications.NotificationKind_NOTIFICATION_KIND_DOCUMENT_REQUEST_CREATED,
		ActorUserID: &actorID,
		EntityType:  &entityType,
		EntityID:    &entityID,
		Title:       &common.I18NItem{Key: "title"},
		Content:     &common.I18NItem{Key: "content"},
		Data:        &notifications.Data{Link: &notifications.Link{To: "/documents/9"}},
	})

	assert.Equal(t, int32(3), notification.GetUserId())
	assert.Equal(
		t,
		notifications.NotificationType_NOTIFICATION_TYPE_WARNING,
		notification.GetType(),
	)
	assert.Equal(
		t,
		notifications.NotificationCategory_NOTIFICATION_CATEGORY_DOCUMENT,
		notification.GetCategory(),
	)
	assert.Equal(
		t,
		notifications.NotificationKind_NOTIFICATION_KIND_DOCUMENT_REQUEST_CREATED,
		notification.GetKind(),
	)
	assert.Equal(t, int32(4), notification.GetActorUserId())
	assert.Equal(t, "documents.document", notification.GetEntityType())
	assert.Equal(t, int64(9), notification.GetEntityId())
	assert.Equal(t, "title", notification.GetTitle().GetKey())
	assert.Equal(t, "/documents/9", notification.GetData().GetLink().GetTo())
}

func TestPrepareUserNotificationReturnsNoopWhenDeliveryDisabled(t *testing.T) {
	t.Parallel()

	notifier := &Notifi{
		preferences: notificationStoreStub{delivery: &notifications.NotificationDelivery{}},
	}
	notification := &notifications.Notification{UserId: 3}
	publish, err := notifier.PrepareUserNotification(t.Context(), nil, notification)

	require.NoError(t, err)
	require.NotNil(t, publish)
	require.NoError(t, publish(t.Context()))
	assert.NotNil(t, notification.GetCreatedAt())
	assert.Equal(t, int64(0), notification.GetId())
}

func TestPublishAfterCommit(t *testing.T) {
	t.Parallel()

	core, logs := observer.New(zap.WarnLevel)
	logger := zap.New(core)
	called := false

	PublishAfterCommit(
		t.Context(),
		logger,
		"test_notification",
		nil,
		func(context.Context) error {
			called = true
			return nil
		},
		func(context.Context) error { return errors.New("publish failed") },
	)

	assert.True(t, called)
	entries := logs.All()
	assert.Len(t, entries, 1)
	assert.Equal(t, "failed to publish notification", entries[0].Message)
	assert.Equal(t, "test_notification", entries[0].ContextMap()["notification_operation"])
}

func TestDiscordEnqueuedWhenAllExistingTargetsDisabled(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	notifier := &Notifi{
		preferences: notificationStoreStub{
			delivery: &notifications.NotificationDelivery{DiscordEnabled: true},
		},
		discordProvider:             "discord",
		discordNotificationsEnabled: true,
	}
	mock.ExpectExec("(?s)INSERT INTO fivenet_discord_notification_outbox.*").
		WillReturnResult(sqlmock.NewResult(0, 1))
	publish, err := notifier.PrepareUserNotification(
		t.Context(),
		db,
		&notifications.Notification{
			UserId:   3,
			Kind:     notifications.NotificationKind_NOTIFICATION_KIND_MAILER_MESSAGE_RECEIVED,
			Category: notifications.NotificationCategory_NOTIFICATION_CATEGORY_MAILER,
		},
	)
	require.NoError(t, err)
	require.NoError(t, publish(t.Context()))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestJobsAndQualificationNotificationsRouteToDiscord(t *testing.T) {
	t.Parallel()

	for _, kind := range []notifications.NotificationKind{
		notifications.NotificationKind_NOTIFICATION_KIND_JOBS_GROUP_LEADERSHIP_ADDED,
		notifications.NotificationKind_NOTIFICATION_KIND_JOBS_GROUP_LEADERSHIP_REMOVED,
		notifications.NotificationKind_NOTIFICATION_KIND_JOBS_GROUP_MEMBER_ADDED,
		notifications.NotificationKind_NOTIFICATION_KIND_JOBS_GROUP_MEMBER_REMOVED,
		notifications.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_RESULT_UPDATED,
		notifications.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_RESULT_DELETED,
		notifications.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_REQUEST_UPDATED,
		notifications.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_REQUEST_ACCEPTED,
		notifications.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_REQUEST_DENIED,
		notifications.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_REQUEST_DELETED,
	} {
		t.Run(kind.String(), func(t *testing.T) {
			t.Parallel()

			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			n := &Notifi{
				preferences: notificationStoreStub{
					delivery: &notifications.NotificationDelivery{DiscordEnabled: true},
				},
				discordProvider:             "discord",
				discordNotificationsEnabled: true,
			}
			mock.ExpectExec("(?s)INSERT INTO fivenet_discord_notification_outbox.*").
				WillReturnResult(sqlmock.NewResult(0, 1))
			publish, err := n.PrepareUserNotification(
				t.Context(),
				db,
				&notifications.Notification{UserId: 3, Kind: kind},
			)
			require.NoError(t, err)
			require.NoError(t, publish(t.Context()))
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestJobsAndQualificationDiscordOptOut(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		category notifications.NotificationCategory
		kind     notifications.NotificationKind
	}{
		{notifications.NotificationCategory_NOTIFICATION_CATEGORY_JOBS, notifications.NotificationKind_NOTIFICATION_KIND_JOBS_GROUP_MEMBER_ADDED},
		{notifications.NotificationCategory_NOTIFICATION_CATEGORY_QUALIFICATIONS, notifications.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_REQUEST_ACCEPTED},
	} {
		t.Run(tt.kind.String(), func(t *testing.T) {
			t.Parallel()

			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			preferences := &recordingPreferenceStore{
				notificationStoreStub: notificationStoreStub{
					delivery: &notifications.NotificationDelivery{DiscordEnabled: false},
				},
			}
			n := &Notifi{
				preferences:                 preferences,
				discordNotificationsEnabled: true,
				discordProvider:             "discord",
			}
			publish, err := n.PrepareUserNotification(
				t.Context(),
				db,
				&notifications.Notification{UserId: 3, Category: tt.category, Kind: tt.kind},
			)
			require.NoError(t, err)
			require.Equal(t, tt.category, preferences.category)
			require.Equal(t, tt.kind, preferences.kind)
			require.NoError(t, publish(t.Context()))
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestNotifyUserRollsBackWhenDiscordQueueInsertFails(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	notifier := &Notifi{
		db: db,
		preferences: notificationStoreStub{
			delivery: &notifications.NotificationDelivery{DiscordEnabled: true},
		},
		discordProvider:             "discord",
		discordNotificationsEnabled: true,
	}
	mock.ExpectBegin()
	mock.ExpectExec("(?s)INSERT INTO fivenet_discord_notification_outbox.*").
		WillReturnError(errors.New("queue unavailable"))
	mock.ExpectRollback()
	err = notifier.NotifyUser(
		t.Context(),
		&notifications.Notification{
			UserId: 3,
			Kind:   notifications.NotificationKind_NOTIFICATION_KIND_MAILER_MESSAGE_RECEIVED,
		},
	)
	require.ErrorContains(t, err, "queue unavailable")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDiscordNotificationsDisabledDoesNotEnqueue(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	notifier := &Notifi{
		preferences: notificationStoreStub{delivery: &notifications.NotificationDelivery{}},
	}
	publish, err := notifier.PrepareUserNotification(t.Context(), db, &notifications.Notification{
		UserId: 3, Kind: notifications.NotificationKind_NOTIFICATION_KIND_MAILER_MESSAGE_RECEIVED,
	})
	require.NoError(t, err)
	require.NoError(t, publish(t.Context()))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDiscordPreferenceDisabledDoesNotEnqueue(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	notifier := &Notifi{
		preferences: notificationStoreStub{
			delivery: &notifications.NotificationDelivery{DiscordEnabled: false},
		},
		discordNotificationsEnabled: true,
		discordProvider:             "discord",
	}
	publish, err := notifier.PrepareUserNotification(
		t.Context(),
		db,
		&notifications.Notification{
			UserId: 3,
			Kind:   notifications.NotificationKind_NOTIFICATION_KIND_MAILER_MESSAGE_RECEIVED,
		},
	)
	require.NoError(t, err)
	require.NoError(t, publish(t.Context()))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestPublishUserNotificationUsesStreamEncoding(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	js := natstest.NewServer(t, natstest.ServerOptions{InProcess: true}).GetJS()
	_, err := js.CreateOrUpdateStream(
		ctx,
		jetstream.StreamConfig{
			Name:      StreamName,
			Subjects:  []string{"notifi.>"},
			Retention: jetstream.InterestPolicy,
		},
	)
	require.NoError(t, err)
	consumer, err := js.CreateOrUpdateConsumer(
		ctx,
		StreamName,
		jetstream.ConsumerConfig{
			FilterSubject: "notifi.user.3",
			AckPolicy:     jetstream.AckNonePolicy,
		},
	)
	require.NoError(t, err)
	messages, err := consumer.Messages()
	require.NoError(t, err)
	defer messages.Stop()
	n := &Notifi{js: js}
	require.NoError(
		t,
		n.publishUserNotification(
			ctx,
			&notifications.Notification{UserId: 3, Id: 9},
			new(int64(2)),
		),
	)
	msg, err := messages.Next(jetstream.NextContext(ctx))
	require.NoError(t, err)
	var event notificationsevents.UserEvent
	require.NoError(t, protoutils.UnmarshalPartialJSON(msg.Data(), &event))
	require.Equal(t, int64(9), event.GetNotification().GetId())
	require.Equal(t, int64(2), event.GetUnreadCount())
}
