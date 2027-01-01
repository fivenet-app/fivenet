package discordnotify

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	pbnotifications "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/notifications"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
)

func Eligible(kind pbnotifications.NotificationKind) bool {
	switch kind {
	case pbnotifications.NotificationKind_NOTIFICATION_KIND_DOCUMENT_APPROVAL_ASSIGNED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_JOBS_GROUP_LEADERSHIP_ADDED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_JOBS_GROUP_LEADERSHIP_REMOVED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_JOBS_GROUP_MEMBER_ADDED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_JOBS_GROUP_MEMBER_REMOVED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_RESULT_UPDATED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_RESULT_DELETED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_REQUEST_UPDATED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_REQUEST_ACCEPTED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_REQUEST_DENIED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_REQUEST_DELETED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_DOCUMENT_REQUEST_CREATED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_DOCUMENT_REQUEST_DECIDED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_DOCUMENT_REQUEST_CANCELLED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_DOCUMENT_RELATION_MENTIONED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_DOCUMENT_ACCESS_GRANTED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_CALENDAR_ENTRY_SHARED,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_CALENDAR_ENTRY_REMINDER,
		pbnotifications.NotificationKind_NOTIFICATION_KIND_MAILER_MESSAGE_RECEIVED:
		return true
	default:
		return false
	}
}

// Enqueue inserts deliveries in the caller's transaction, independently of inbox delivery.
func Enqueue(
	ctx context.Context,
	db qrm.DB,
	n *pbnotifications.Notification,
	provider string,
) error {
	if !Eligible(n.GetKind()) {
		return nil
	}
	users := table.FivenetUserAccounts
	acc := table.FivenetAccounts
	oauth := table.FivenetAccountsOauth2
	settings := table.FivenetAccountNotificationSettings
	out := table.FivenetDiscordNotificationOutbox
	var eventStart *time.Time
	var occurrenceKey string
	expiry := time.Now().UTC().Add(24 * time.Hour)
	if n.GetKind() == pbnotifications.NotificationKind_NOTIFICATION_KIND_CALENDAR_ENTRY_REMINDER {
		expiry = time.Now().UTC().Add(5 * time.Minute)
		if link, err := url.Parse(n.GetData().GetLink().GetTo()); err == nil {
			occurrenceKey = link.Query().Get("entryKey")
			parts := strings.Split(occurrenceKey, ":")
			if len(parts) >= 3 && (parts[0] == "manual" || parts[0] == "recurring") {
				if ts, err := strconv.ParseInt(parts[len(parts)-1], 10, 64); err == nil && ts > 0 {
					start := time.Unix(ts, 0).UTC()
					eventStart = &start
					if end := start.Add(time.Minute); end.Before(expiry) {
						expiry = end
					}
				}
			}
		}
	}
	eventTime := mysql.NULL
	eventID := mysql.NULL
	occurrence := mysql.NULL
	if n.GetEntityId() > 0 {
		eventID = mysql.Int64(n.GetEntityId())
	}
	if occurrenceKey != "" && len(occurrenceKey) <= 128 {
		occurrence = mysql.String(occurrenceKey)
	}
	if eventStart != nil {
		eventTime = mysql.TimestampT(*eventStart)
	}
	sel := users.SELECT(users.AccountID, mysql.Int32(n.GetUserId()), oauth.ExternalID, mysql.Int32(int32(n.GetCategory())), mysql.Int32(int32(n.GetKind())), mysql.TimestampT(expiry), eventTime, eventID, occurrence).
		FROM(users.INNER_JOIN(acc, acc.ID.EQ(users.AccountID)).INNER_JOIN(oauth, oauth.AccountID.EQ(acc.ID)).INNER_JOIN(settings, settings.AccountID.EQ(acc.ID))).
		WHERE(mysql.AND(users.UserID.EQ(mysql.Int32(n.GetUserId())), acc.Enabled.IS_TRUE(), acc.DeletedAt.IS_NULL(), oauth.Provider.EQ(mysql.String(provider)), settings.DiscordOptIn.IS_TRUE(), settings.DiscordDnd.IS_FALSE())).
		DISTINCT()
	_, err := out.INSERT(out.AccountID, out.UserID, out.DiscordUserID, out.Category, out.Kind, out.ExpiresAt, out.EventStart, out.EntityID, out.OccurrenceKey).
		QUERY(sel).
		ExecContext(ctx, db)
	if err != nil {
		return fmt.Errorf("enqueue discord notification: %w", err)
	}
	return nil
}
