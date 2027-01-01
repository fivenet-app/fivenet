package dmnotifications

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/diamondburned/arikawa/v3/api"
	"github.com/diamondburned/arikawa/v3/discord"
	"github.com/diamondburned/arikawa/v3/utils/httputil"
	calendarentries "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/calendar/entries"
	pb "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/notifications"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/timestamp"
	pbuserinfo "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/userinfo"
	"github.com/fivenet-app/fivenet/v2026/i18n"
	"github.com/fivenet-app/fivenet/v2026/pkg/discordnotify"
	"github.com/fivenet-app/fivenet/v2026/pkg/userinfo"
	calendarstore "github.com/fivenet-app/fivenet/v2026/stores/calendar"
	notificationsstore "github.com/fivenet-app/fivenet/v2026/stores/notifications"
	"github.com/go-jet/jet/v2/qrm"
	"github.com/stretchr/testify/require"
)

type testPreferences struct {
	notificationsstore.IStore

	enabled bool
}

type reminderUsers struct{ userinfo.UserInfoRetriever }

func (reminderUsers) GetUserInfo(_ context.Context, id int32) (*pbuserinfo.UserInfo, error) {
	return &pbuserinfo.UserInfo{UserId: id}, nil
}

type reminderCalendar struct {
	calendarstore.IStore

	entry *calendarentries.CalendarEntry
}

func (c reminderCalendar) GetUpcomingEntries(
	context.Context,
	*pbuserinfo.UserInfo,
	calendarstore.GetUpcomingEntriesOptions,
) ([]*calendarentries.CalendarEntry, error) {
	return []*calendarentries.CalendarEntry{c.entry}, nil
}

func (c reminderCalendar) FilterUpcomingCalendarEntries(
	entries []*calendarentries.CalendarEntry,
	_ *pbuserinfo.UserInfo,
) []*calendarentries.CalendarEntry {
	return entries
}

func TestReminderStillValidWithSubsecondStart(t *testing.T) {
	t.Parallel()

	start := time.Unix(1800000000, 0).UTC()
	key := "manual:11:1800000000"
	id := int64(11)
	w := &Worker{
		users: reminderUsers{},
		calendar: reminderCalendar{entry: &calendarentries.CalendarEntry{
			Id:         id,
			StartTime:  timestamp.New(start.Add(500 * time.Millisecond)),
			Occurrence: &calendarentries.CalendarEntryOccurrence{Key: key},
		}},
	}
	valid, err := w.reminderStillValid(
		t.Context(),
		&discordnotify.Delivery{UserID: 9, EntityID: &id, OccurrenceKey: &key, EventStart: &start},
	)
	require.NoError(t, err)
	require.True(t, valid)
}

func (p testPreferences) ResolveDelivery(
	context.Context,
	int32,
	pb.NotificationCategory,
	pb.NotificationKind,
	...qrm.DB,
) (*pb.NotificationDelivery, error) {
	return &pb.NotificationDelivery{DiscordEnabled: p.enabled}, nil
}

func TestDeliveryRetryAndPermanentFailure(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name     string
		err      error
		attempts int32
		want     string
	}{
		{"retry network failure", errors.New("offline"), 1, "pending"},
		{"stop after retry", errors.New("offline"), 2, "failed"},
		{"blocked dm", &httputil.HTTPError{Status: 403}, 1, "failed"},
		{"retry rate limit", &httputil.HTTPError{Status: 429}, 1, "pending"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			w := &Worker{
				db:          db,
				i18n:        &i18n.Dummy{},
				provider:    "discord",
				publicURL:   "https://example.test",
				retries:     1,
				delay:       time.Minute,
				preferences: testPreferences{enabled: true},
				send:        func(discord.UserID, api.SendMessageData) error { return tt.err },
			}
			item := &discordnotify.Delivery{
				ID:            5,
				AccountID:     8,
				UserID:        9,
				DiscordUserID: "123456789",
				Category:      int32(pb.NotificationCategory_NOTIFICATION_CATEGORY_MAILER),
				Kind:          int32(pb.NotificationKind_NOTIFICATION_KIND_MAILER_MESSAGE_RECEIVED),
				Attempts:      tt.attempts,
				ExpiresAt:     time.Now().Add(time.Hour),
				Token:         "lease",
			}
			mock.ExpectQuery("(?s)SELECT .*fivenet_accounts_oauth2.*").
				WillReturnRows(sqlmock.NewRows([]string{"Settings.account_id", "Settings.enabled", "Settings.dnd"}).AddRow(8, true, false))
			mock.ExpectQuery("(?s)SELECT .*fivenet_user_accounts.*").
				WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(8))
			mock.ExpectExec("UPDATE fivenet_discord_notification_outbox").
				WithArgs(tt.want, nil, nil, sqlmock.AnyArg(), "discord delivery failed", int64(5), "lease").
				WillReturnResult(sqlmock.NewResult(0, 1))
			require.NoError(t, w.process(t.Context(), item))
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestEmbedContainsNoMessageContents(t *testing.T) {
	t.Parallel()

	w := &Worker{i18n: &i18n.Dummy{}, publicURL: "https://example.test"}
	msg := w.message(
		&discordnotify.Delivery{
			Category: int32(pb.NotificationCategory_NOTIFICATION_CATEGORY_MAILER),
			Kind:     int32(pb.NotificationKind_NOTIFICATION_KIND_MAILER_MESSAGE_RECEIVED),
		},
	)
	require.Len(t, msg.Embeds, 1)
	require.NotEmpty(t, msg.Components)
}

func TestJobsAndQualificationEmbedsUseGenericLocalizedContent(t *testing.T) {
	t.Parallel()

	w := &Worker{i18n: &i18n.Dummy{}, publicURL: "https://example.test"}
	for _, tt := range []struct {
		kind     pb.NotificationKind
		category pb.NotificationCategory
		key      string
	}{
		{pb.NotificationKind_NOTIFICATION_KIND_JOBS_GROUP_MEMBER_ADDED, pb.NotificationCategory_NOTIFICATION_CATEGORY_JOBS, "jobs"},
		{pb.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_RESULT_DELETED, pb.NotificationCategory_NOTIFICATION_CATEGORY_QUALIFICATIONS, "qualification_result"},
		{pb.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_REQUEST_ACCEPTED, pb.NotificationCategory_NOTIFICATION_CATEGORY_QUALIFICATIONS, "qualification_request"},
	} {
		message := w.message(
			&discordnotify.Delivery{Kind: int32(tt.kind), Category: int32(tt.category)},
		)
		require.Len(t, message.Embeds, 1)
		require.Contains(t, message.Embeds[0].Title, "discord.notifications."+tt.key+".title")
		require.Contains(
			t,
			message.Embeds[0].Description,
			"discord.notifications."+tt.key+".description",
		)
		require.NotEmpty(t, message.Components)
	}
}

func TestPausedOrUnlinkedAccountsDoNotSend(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name         string
		account      int
		enabled, dnd bool
	}{
		{"paused", 8, true, true}, {"disabled", 8, false, false}, {"relinked", 10, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			sent := false
			w := &Worker{
				db:       db,
				i18n:     &i18n.Dummy{},
				provider: "discord",
				retries:  1,
				send:     func(discord.UserID, api.SendMessageData) error { sent = true; return nil },
			}
			item := &discordnotify.Delivery{
				ID:            5,
				AccountID:     8,
				UserID:        9,
				DiscordUserID: "123456789",
				Attempts:      1,
				ExpiresAt:     time.Now().Add(time.Hour),
				Token:         "lease",
			}
			mock.ExpectQuery("(?s)SELECT .*fivenet_accounts_oauth2.*").
				WillReturnRows(sqlmock.NewRows([]string{"Settings.account_id", "Settings.enabled", "Settings.dnd"}).AddRow(tt.account, tt.enabled, tt.dnd))
			mock.ExpectExec("UPDATE fivenet_discord_notification_outbox").
				WithArgs("skipped", nil, nil, sqlmock.AnyArg(), "disabled or paused", int64(5), "lease").
				WillReturnResult(sqlmock.NewResult(0, 1))
			require.NoError(t, w.process(t.Context(), item))
			require.False(t, sent)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestExpiredReminderIsSkippedWithoutSending(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	sent := false
	w := &Worker{
		db:      db,
		retries: 1,
		send:    func(discord.UserID, api.SendMessageData) error { sent = true; return nil },
	}
	item := &discordnotify.Delivery{
		ID:        5,
		AccountID: 8,
		UserID:    9,
		Attempts:  1,
		ExpiresAt: time.Now().Add(-time.Second),
		Token:     "lease",
	}
	mock.ExpectExec("UPDATE fivenet_discord_notification_outbox").
		WithArgs("skipped", nil, nil, sqlmock.AnyArg(), "expired", int64(5), "lease").
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, w.process(t.Context(), item))
	require.False(t, sent)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestChangedDiscordPreferenceSkipsQueuedDelivery(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	sent := false
	w := &Worker{
		db:          db,
		provider:    "discord",
		retries:     1,
		preferences: testPreferences{enabled: false},
		send:        func(discord.UserID, api.SendMessageData) error { sent = true; return nil },
	}
	item := &discordnotify.Delivery{
		ID:            5,
		AccountID:     8,
		UserID:        9,
		DiscordUserID: "123456789",
		Category:      int32(pb.NotificationCategory_NOTIFICATION_CATEGORY_MAILER),
		Kind:          int32(pb.NotificationKind_NOTIFICATION_KIND_MAILER_MESSAGE_RECEIVED),
		Attempts:      1,
		ExpiresAt:     time.Now().Add(time.Hour),
		Token:         "lease",
	}
	mock.ExpectQuery("(?s)SELECT .*fivenet_accounts_oauth2.*").
		WillReturnRows(sqlmock.NewRows([]string{"Settings.account_id", "Settings.enabled", "Settings.dnd"}).AddRow(8, true, false))
	mock.ExpectQuery("(?s)SELECT .*fivenet_user_accounts.*").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(8))
	mock.ExpectExec("UPDATE fivenet_discord_notification_outbox").
		WithArgs("skipped", nil, nil, sqlmock.AnyArg(), "discord preference disabled", int64(5), "lease").
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, w.process(t.Context(), item))
	require.False(t, sent)
	require.NoError(t, mock.ExpectationsWereMet())
}
