package calendar

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"time"

	calendarentries "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/calendar/entries"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/common"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/notifications"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/userinfo"
	"github.com/fivenet-app/fivenet/v2026/pkg/dbutils"
	"github.com/fivenet-app/fivenet/v2026/pkg/notifi"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	calendarstore "github.com/fivenet-app/fivenet/v2026/stores/calendar"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
	"go.uber.org/fx"
	"go.uber.org/zap"
)

// StartPersonalReminderWorker starts the personal reminder worker.
// Personal reminders run in the application server, independently of Discord.
func StartPersonalReminderWorker(lc fx.Lifecycle, s *Server) {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	lc.Append(fx.StartHook(func(context.Context) error {
		wg.Go(func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if err := s.runPersonalReminders(ctx, time.Now()); err != nil {
						s.logger.Error("personal reminder scan failed", zap.Error(err))
					}
				}
			}
		})
		return nil
	}))
	lc.Append(fx.StopHook(func(context.Context) error {
		cancel()
		wg.Wait()
		return nil
	}))
}

func personalReminderDue(now, start time.Time, offset int32) bool {
	due := start.Add(-time.Duration(offset) * time.Second)
	if now.Before(due) {
		return false
	}
	if offset == 0 {
		return !now.After(start.Add(time.Minute))
	}
	return now.Before(start) && now.Sub(due) <= 5*time.Minute
}

func (s *Server) runPersonalReminders(ctx context.Context, now time.Time) error {
	// Only creators or users with a series/occurrence RSVP can receive these
	// reminders; calendar visibility and effective RSVP are checked below.
	u := table.FivenetUser
	e := table.FivenetCalendarEntries
	r := table.FivenetCalendarRsvp
	o := table.FivenetCalendarRsvpOccurrence
	ua := table.FivenetUserAccounts
	a := table.FivenetAccounts
	eligible := e.SELECT(e.ID.AS("entry_id"), e.CreatorID.AS("user_id")).
		WHERE(e.CreatorID.IS_NOT_NULL()).
		UNION(r.SELECT(r.EntryID.AS("entry_id"), r.UserID.AS("user_id"))).
		UNION(o.SELECT(o.EntryID.AS("entry_id"), o.UserID.AS("user_id"))).
		AsTable("eligible")
	eligibleUser := mysql.IntegerColumn("user_id").From(eligible)
	eligibleEntry := mysql.IntegerColumn("entry_id").From(eligible)
	activeAccount := mysql.EXISTS(
		ua.SELECT(mysql.Int(1)).FROM(ua.INNER_JOIN(a, a.ID.EQ(ua.AccountID))).WHERE(
			ua.UserID.EQ(u.ID).AND(a.Enabled.IS_TRUE()).AND(a.DeletedAt.IS_NULL())),
	)
	stmt := u.SELECT(u.ID.AS("user_id"), mysql.COALESCE(u.Job, mysql.String("")).AS("job"), mysql.COALESCE(u.JobGrade, mysql.Int32(0)).AS("job_grade")).
		FROM(u.INNER_JOIN(eligible, eligibleUser.EQ(u.ID)).INNER_JOIN(e, e.ID.EQ(eligibleEntry))).
		WHERE(mysql.AND(
			u.DeletedAt.IS_NULL(),
			mysql.OR(u.Disabled.IS_FALSE(), u.Disabled.IS_NULL()), e.DeletedAt.IS_NULL(),
			mysql.OR(e.Closed.IS_FALSE(), e.Closed.IS_NULL()),
			e.StartTime.LT_EQ(mysql.TimestampT(now.Add(30*time.Minute))),
			mysql.OR(e.StartTime.GT_EQ(mysql.TimestampT(now.Add(-time.Minute))), mysql.AND(e.Recurring.IS_NOT_NULL(), mysql.OR(e.RecurringUntil.IS_NULL(), e.RecurringUntil.GT_EQ(mysql.TimestampT(now.Add(-time.Minute)))))),
			activeAccount),
		).
		DISTINCT()
	var candidates []struct {
		UserID   int32  `alias:"user_id"`
		Job      string `alias:"job"`
		JobGrade int32  `alias:"job_grade"`
	}
	if err := stmt.QueryContext(
		ctx,
		s.db,
		&candidates,
	); err != nil &&
		!errors.Is(err, qrm.ErrNoRows) {
		return err
	}
	users := make([]*userinfo.UserInfo, 0, len(candidates))
	for _, candidate := range candidates {
		users = append(
			users,
			&userinfo.UserInfo{
				UserId:   candidate.UserID,
				Job:      candidate.Job,
				JobGrade: candidate.JobGrade,
			},
		)
	}
	for _, user := range users {
		if err := s.processPersonalReminders(ctx, now, user); err != nil {
			s.logger.Warn(
				"failed to process personal reminders",
				zap.Int32("user_id", user.GetUserId()),
				zap.Error(err),
			)
		}
	}
	return nil
}

func (s *Server) processPersonalReminders(
	ctx context.Context,
	now time.Time,
	user *userinfo.UserInfo,
) error {
	offsets, _, err := s.getPersonalReminderSettings(ctx, user.GetUserId())
	if err != nil {
		return err
	}
	if len(offsets) == 0 {
		return nil
	}
	entries, err := s.store.GetUpcomingEntries(
		ctx,
		user,
		calendarstore.GetUpcomingEntriesOptions{Seconds: 1800},
	)
	if err != nil {
		return err
	}
	entries = s.store.FilterUpcomingCalendarEntries(entries, user)
	for _, entry := range entries {
		occurrence := entry.GetOccurrence()
		if occurrence == nil || occurrence.GetKey() == "" ||
			occurrence.GetKind() == calendarentries.CalendarEntryOccurrenceKind_CALENDAR_ENTRY_OCCURRENCE_KIND_BIRTHDAY ||
			entry.GetClosed() ||
			entry.GetStartTime() == nil {
			continue
		}
		for _, offset := range offsets {
			if !personalReminderDue(now, entry.GetStartTime().AsTime(), offset) {
				continue
			}
			if err := s.createPersonalReminder(ctx, user, entry, offset); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) createPersonalReminder(
	ctx context.Context,
	user *userinfo.UserInfo,
	entry *calendarentries.CalendarEntry,
	offset int32,
) error {
	// Reload visibility and the occurrence before insertion so changes made
	// since the scan do not result in a stale reminder.
	key := entry.GetOccurrence().GetKey()
	current, err := s.store.GetUpcomingEntries(
		ctx,
		user,
		calendarstore.GetUpcomingEntriesOptions{Seconds: 1800},
	)
	if err != nil {
		return err
	}
	var latest *calendarentries.CalendarEntry
	for _, candidate := range s.store.FilterUpcomingCalendarEntries(current, user) {
		if candidate.GetId() == entry.GetId() && candidate.GetOccurrence().GetKey() == key {
			latest = candidate
			break
		}
	}
	if latest == nil || latest.GetClosed() || latest.GetStartTime() == nil ||
		!personalReminderDue(time.Now(), latest.GetStartTime().AsTime(), offset) {
		return nil
	}
	entry = latest
	// Reload RSVP just before insertion, including occurrence overrides.
	rsvpKey := ""
	if entry.GetOccurrence().
		GetKind() ==
		calendarentries.CalendarEntryOccurrenceKind_CALENDAR_ENTRY_OCCURRENCE_KIND_RECURRING {
		rsvpKey = key
	}
	rsvp, err := s.store.GetRSVPCalendarEntry(ctx, entry.GetId(), user.GetUserId(), rsvpKey)
	if err != nil {
		return err
	}
	response := rsvp.GetResponse()
	if response == calendarentries.RsvpResponses_RSVP_RESPONSES_NO ||
		response == calendarentries.RsvpResponses_RSVP_RESPONSES_HIDDEN {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t := table.FivenetCalendarPersonalReminderSends
	_, err = t.INSERT(t.UserID, t.EntryID, t.OccurrenceKey, t.OffsetSeconds).
		VALUES(user.GetUserId(), entry.GetId(), key, offset).
		ExecContext(ctx, tx)
	if dbutils.IsDuplicateError(err) {
		return nil
	}
	if err != nil {
		return err
	}

	entity := "calendar.entry"
	id := entry.GetId()
	calendarID := entry.GetCalendarId()
	n := notifi.NewUserNotification(notifi.UserNotificationParams{
		UserID:     user.GetUserId(),
		EntityType: &entity,
		EntityID:   &id,
		Category:   notifications.NotificationCategory_NOTIFICATION_CATEGORY_CALENDAR,
		Kind:       notifications.NotificationKind_NOTIFICATION_KIND_CALENDAR_ENTRY_REMINDER,
		Type:       notifications.NotificationType_NOTIFICATION_TYPE_INFO,
		Title: &common.I18NItem{
			Key: "notifications.calendar.personal_reminder.title",
		},
		Content: &common.I18NItem{
			Key:        "notifications.calendar.personal_reminder.content",
			Parameters: map[string]string{"title": entry.GetTitle()},
		},
		Data: &notifications.Data{
			Link: &notifications.Link{
				To: fmt.Sprintf(
					"/calendar/month/%s?entryKey=%s",
					entry.GetStartTime().AsTime().UTC().Format("2006-01-02"),
					url.QueryEscape(key),
				),
			},
			Calendar: &notifications.CalendarData{CalendarId: &calendarID, CalendarEntryId: &id},
		},
	})
	publish, err := s.notif.PrepareUserNotification(ctx, tx, n)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	notifi.PublishAfterCommit(ctx, s.logger, "calendar_personal_reminder", publish)
	return nil
}
