package discordnotify

import (
	"context"
	"errors"

	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
)

var ErrNotLinked = errors.New("discord account not linked")

type Settings struct {
	AccountID int64 `alias:"account_id"`
	Enabled   bool  `alias:"enabled"`
	DND       bool  `alias:"dnd"`
}

func ResolveSettings(
	ctx context.Context,
	db qrm.DB,
	provider, discordID string,
) (*Settings, error) {
	oauth := table.FivenetAccountsOauth2
	account := table.FivenetAccounts
	s := table.FivenetAccountNotificationSettings
	stmt := oauth.SELECT(oauth.AccountID.AS("Settings.account_id"), mysql.COALESCE(s.DiscordOptIn, mysql.Bool(false)).AS("Settings.enabled"), mysql.COALESCE(s.DiscordDnd, mysql.Bool(false)).AS("Settings.dnd")).
		FROM(oauth.INNER_JOIN(account, account.ID.EQ(oauth.AccountID)).LEFT_JOIN(s, s.AccountID.EQ(account.ID))).
		WHERE(mysql.AND(oauth.Provider.EQ(mysql.String(provider)), oauth.ExternalID.EQ(mysql.String(discordID)), account.Enabled.IS_TRUE(), account.DeletedAt.IS_NULL())).
		LIMIT(1)
	var dest Settings
	if err := stmt.QueryContext(ctx, db, &dest); err != nil {
		if errors.Is(err, qrm.ErrNoRows) {
			return nil, ErrNotLinked
		}
		return nil, err
	}
	return &dest, nil
}

// SetControl updates one account-level switch without changing the other.
func SetControl(ctx context.Context, db qrm.DB, accountID int64, control string, value bool) error {
	s := table.FivenetAccountNotificationSettings
	var stmt mysql.InsertStatement
	switch control {
	case "enabled":
		stmt = s.INSERT(s.AccountID, s.DiscordOptIn, s.Revision).
			VALUES(accountID, value, 1).
			ON_DUPLICATE_KEY_UPDATE(s.DiscordOptIn.SET(mysql.Bool(value)), s.Revision.SET(s.Revision.ADD(mysql.Int64(1))))
	case "dnd":
		stmt = s.INSERT(s.AccountID, s.DiscordDnd, s.Revision).
			VALUES(accountID, value, 1).
			ON_DUPLICATE_KEY_UPDATE(s.DiscordDnd.SET(mysql.Bool(value)), s.Revision.SET(s.Revision.ADD(mysql.Int64(1))))
	default:
		return errors.New("unknown notification control")
	}
	_, err := stmt.ExecContext(ctx, db)
	return err
}

// CancelPending prevents notifications queued before a pause or opt-out from
// being delivered if the account later resumes.
func CancelPending(ctx context.Context, db qrm.DB, accountID int64) error {
	t := table.FivenetDiscordNotificationOutbox
	_, err := t.UPDATE(t.State, t.LeaseToken, t.LeaseUntil, t.LastError).
		SET("skipped", nil, nil, "disabled or paused").
		WHERE(t.AccountID.EQ(mysql.Int64(accountID)).AND(t.State.EQ(mysql.String("pending")))).
		ExecContext(ctx, db)
	return err
}
