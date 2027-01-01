// Package accountnotifications manages notification settings shared by an account.
package accountnotifications

import (
	"context"
	"errors"
	"fmt"

	eventsproto "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/notifications/events"
	"github.com/fivenet-app/fivenet/v2026/pkg/events"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
)

func Get(
	ctx context.Context,
	db qrm.DB,
	accountID int64,
) (*eventsproto.AccountNotificationSettings, error) {
	t := table.FivenetAccountNotificationSettings
	var rows []*eventsproto.AccountNotificationSettings
	err := t.
		SELECT(
			t.BrowserDnd.AS(
				"AccountNotificationSettings.browser_dnd",
			),
			t.DiscordDnd.AS("AccountNotificationSettings.discord_dnd"),
			t.DiscordOptIn.AS("AccountNotificationSettings.discord_opt_in"),
			t.Revision.AS("AccountNotificationSettings.revision"),
		).
		WHERE(t.AccountID.EQ(mysql.Int64(accountID))).
		LIMIT(1).
		QueryContext(ctx, db, &rows)
	if err != nil && !errors.Is(err, qrm.ErrNoRows) {
		return nil, err
	}
	if len(rows) == 0 {
		return &eventsproto.AccountNotificationSettings{}, nil
	}
	return rows[0], nil
}

func SetBrowserDND(ctx context.Context, db qrm.DB, accountID int64, value bool) error {
	t := table.FivenetAccountNotificationSettings
	_, err := t.INSERT(t.AccountID, t.BrowserDnd, t.Revision).
		VALUES(accountID, value, 1).
		ON_DUPLICATE_KEY_UPDATE(
			t.BrowserDnd.SET(mysql.Bool(value)),
			t.Revision.SET(t.Revision.ADD(mysql.Int64(1))),
		).
		ExecContext(ctx, db)
	return err
}
func Subject(accountID int64) string { return fmt.Sprintf("notifi.account.%d", accountID) }

func Publish(
	ctx context.Context,
	js *events.JSWrapper,
	accountID int64,
	settings *eventsproto.AccountNotificationSettings,
) error {
	_, err := js.PublishProto(
		ctx,
		Subject(accountID),
		&eventsproto.AccountEvent{NotificationSettings: settings},
	)
	return err
}
