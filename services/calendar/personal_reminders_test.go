package calendar

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	calendarentries "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/calendar/entries"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/notifications"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/timestamp"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/userinfo"
	pbcalendar "github.com/fivenet-app/fivenet/v2026/gen/go/proto/services/calendar"
	"github.com/fivenet-app/fivenet/v2026/pkg/grpc/auth"
	"github.com/fivenet-app/fivenet/v2026/pkg/notifi"
	calendarstore "github.com/fivenet-app/fivenet/v2026/stores/calendar"
	"github.com/go-jet/jet/v2/qrm"
	driver "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestPersonalReminderDue(t *testing.T) {
	t.Parallel()

	start := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		now    time.Time
		offset int32
		want   bool
	}{
		{"before due", start.Add(-16 * time.Minute), 900, false},
		{"on time", start.Add(-15 * time.Minute), 900, true},
		{"slightly late", start.Add(-11 * time.Minute), 900, true},
		{"too late", start.Add(-9 * time.Minute), 900, false},
		{"prestart after start", start, 900, false},
		{"start early", start.Add(-time.Second), 0, false},
		{"start now", start, 0, true},
		{"start grace", start.Add(time.Minute), 0, true},
		{"start expired", start.Add(time.Minute + time.Second), 0, false},
	}
	for _, tt := range tests {
		t.Run(
			tt.name,
			func(t *testing.T) {
				t.Parallel()
				require.Equal(t, tt.want, personalReminderDue(tt.now, start, tt.offset))
			},
		)
	}
}

func TestNormalizePersonalReminderTimes(t *testing.T) {
	t.Parallel()

	got, err := normalizePersonalReminderTimes([]int32{900, 0, 900, 60})
	require.NoError(t, err)
	require.Equal(t, []int32{0, 60, 900}, got)
	got, err = normalizePersonalReminderTimes(nil)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Empty(t, got)
	_, err = normalizePersonalReminderTimes([]int32{5})
	require.Error(t, err)
}

func TestGetPersonalReminderSettingsDefaultsAndEmpty(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	s := &Server{db: db}
	mock.ExpectQuery("SELECT .*reminder_times").WithArgs(7).WillReturnError(sql.ErrNoRows)
	times, initialized, err := s.getPersonalReminderSettings(t.Context(), 7)
	require.NoError(t, err)
	require.False(t, initialized)
	require.Equal(t, []int32{0, 900}, times)
	mock.ExpectQuery("SELECT .*reminder_times").
		WithArgs(7).
		WillReturnRows(sqlmock.NewRows([]string{"reminder_times"}).AddRow("[]"))
	times, initialized, err = s.getPersonalReminderSettings(t.Context(), 7)
	require.NoError(t, err)
	require.True(t, initialized)
	require.Empty(t, times)
	require.NoError(t, mock.ExpectationsWereMet())
}

type reminderTestStore struct {
	calendarstore.IStore

	entry    *calendarentries.CalendarEntry
	response calendarentries.RsvpResponses
	rsvpKey  string
}

func (s *reminderTestStore) GetUpcomingEntries(
	context.Context,
	*userinfo.UserInfo,
	calendarstore.GetUpcomingEntriesOptions,
) ([]*calendarentries.CalendarEntry, error) {
	return []*calendarentries.CalendarEntry{s.entry}, nil
}

func (s *reminderTestStore) FilterUpcomingCalendarEntries(
	entries []*calendarentries.CalendarEntry,
	_ *userinfo.UserInfo,
) []*calendarentries.CalendarEntry {
	return entries
}

func (s *reminderTestStore) GetRSVPCalendarEntry(
	_ context.Context,
	_ int64,
	_ int32,
	key string,
) (*calendarentries.CalendarEntryRSVP, error) {
	s.rsvpKey = key
	return &calendarentries.CalendarEntryRSVP{Response: s.response}, nil
}

type reminderTestNotifier struct {
	notifi.INotifi

	items     []*notifications.Notification
	published int
}

func (n *reminderTestNotifier) PrepareUserNotification(
	_ context.Context,
	_ qrm.DB,
	item *notifications.Notification,
) (func(context.Context) error, error) {
	n.items = append(n.items, item)
	return func(context.Context) error { n.published++; return nil }, nil
}

func TestCreatePersonalReminderTransactionAndDecline(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	entryID := int64(11)
	entry := &calendarentries.CalendarEntry{
		Id:         entryID,
		CalendarId: 22,
		Title:      "Example",
		StartTime:  timestamp.New(time.Now().Add(15 * time.Minute)),
		Occurrence: &calendarentries.CalendarEntryOccurrence{Key: "manual:11:123"},
	}
	st := &reminderTestStore{
		entry:    entry,
		response: calendarentries.RsvpResponses_RSVP_RESPONSES_INVITED,
	}
	notifier := &reminderTestNotifier{}
	s := &Server{db: db, store: st, notif: notifier, logger: zap.NewNop()}
	user := &userinfo.UserInfo{UserId: 7}
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO fivenet_calendar_personal_reminder_sends").
		WithArgs(7, 11, "manual:11:123", 900).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	require.NoError(t, s.createPersonalReminder(t.Context(), user, entry, 900))
	require.Empty(t, st.rsvpKey, "non-recurring entries must use the series RSVP")
	require.Len(t, notifier.items, 1)
	require.Equal(
		t,
		"/calendar/month/"+entry.GetStartTime().
			AsTime().
			UTC().
			Format("2006-01-02")+
			"?entryKey=manual%3A11%3A123",
		notifier.items[0].GetData().GetLink().GetTo(),
	)
	require.Equal(
		t,
		notifications.NotificationKind_NOTIFICATION_KIND_CALENDAR_ENTRY_REMINDER,
		notifier.items[0].GetKind(),
	)
	require.Equal(t, 1, notifier.published)
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO fivenet_calendar_personal_reminder_sends").
		WithArgs(7, 11, "manual:11:123", 900).
		WillReturnError(&driver.MySQLError{Number: 1062, Message: "duplicate"})
	mock.ExpectRollback()
	require.NoError(t, s.createPersonalReminder(t.Context(), user, entry, 900))
	require.Len(t, notifier.items, 1)
	require.Equal(t, 1, notifier.published)
	st.response = calendarentries.RsvpResponses_RSVP_RESPONSES_NO
	require.NoError(t, s.createPersonalReminder(t.Context(), user, entry, 900))
	require.Len(t, notifier.items, 1)
	entry.Occurrence.Kind = calendarentries.CalendarEntryOccurrenceKind_CALENDAR_ENTRY_OCCURRENCE_KIND_RECURRING
	entry.Occurrence.Key = "recurring:11:1:123"
	require.NoError(t, s.createPersonalReminder(t.Context(), user, entry, 900))
	require.Equal(t, "recurring:11:1:123", st.rsvpKey)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestInitializePersonalReminderSettingsKeepsExistingValue(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	s := &Server{db: db}
	ctx := auth.ContextWithUserInfo(t.Context(), &userinfo.UserInfo{UserId: 7})
	mock.ExpectExec("INSERT INTO fivenet_user_calendar_reminder_settings").
		WithArgs(7, "[0,900]").
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT .*reminder_times").
		WithArgs(7).
		WillReturnRows(sqlmock.NewRows([]string{"reminder_times"}).AddRow("[]"))
	response, err := s.SetCalendarReminderSettings(
		ctx,
		&pbcalendar.SetCalendarReminderSettingsRequest{
			ReminderTimes:  []int32{900, 0},
			InitializeOnly: true,
		},
	)
	require.NoError(t, err)
	require.Empty(t, response.GetReminderTimes())
	require.NoError(t, mock.ExpectationsWereMet())
}
