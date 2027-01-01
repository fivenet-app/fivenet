package discordnotify

import (
	"context"
	"database/sql"
	"errors"
	"time"
	"uuid"

	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
)

type Delivery struct {
	ID            int64      `alias:"id"`
	AccountID     int64      `alias:"account_id"`
	UserID        int32      `alias:"user_id"`
	DiscordUserID string     `alias:"discord_user_id"`
	Category      int32      `alias:"category"`
	Kind          int32      `alias:"kind"`
	Attempts      int32      `alias:"attempts"`
	ExpiresAt     time.Time  `alias:"expires_at"`
	EventStart    *time.Time `alias:"event_start"`
	EntityID      *int64     `alias:"entity_id"`
	OccurrenceKey *string    `alias:"occurrence_key"`
	Token         string
}

// Claim leases one pending delivery under a row lock. Expired leases recover
// work after a process crash; a token prevents a stale worker updating it.
func Claim(ctx context.Context, db *sql.DB, now time.Time) (*Delivery, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	t := table.FivenetDiscordNotificationOutbox
	var rows []Delivery
	stmt := t.SELECT(
		t.ID.AS("Delivery.id"),
		t.AccountID.AS("Delivery.account_id"),
		t.UserID.AS("Delivery.user_id"),
		t.DiscordUserID.AS("Delivery.discord_user_id"),
		t.Category.AS("Delivery.category"),
		t.Kind.AS("Delivery.kind"),
		t.Attempts.AS("Delivery.attempts"),
		t.ExpiresAt.AS("Delivery.expires_at"),
		t.EventStart.AS("Delivery.event_start"),
		t.EntityID.AS("Delivery.entity_id"), t.OccurrenceKey.AS("Delivery.occurrence_key"),
	).
		WHERE(mysql.AND(
			t.State.EQ(
				mysql.String("pending"),
			),
			t.NextAttemptAt.LT_EQ(mysql.TimestampT(now)),
			mysql.OR(t.LeaseUntil.IS_NULL(), t.LeaseUntil.LT_EQ(mysql.TimestampT(now))),
		)).
		ORDER_BY(t.ID.ASC()).
		LIMIT(1).
		FOR(mysql.UPDATE())
	if err := stmt.QueryContext(ctx, tx, &rows); err != nil && !errors.Is(err, qrm.ErrNoRows) {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	item := rows[0]
	item.Token = uuid.New().String()
	item.Attempts++
	_, err = t.UPDATE(
		t.LeaseToken,
		t.LeaseUntil,
		t.Attempts).
		SET(item.Token, now.Add(2*time.Minute), item.Attempts).
		WHERE(t.ID.EQ(mysql.Int64(item.ID))).
		ExecContext(ctx, tx)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &item, nil
}

func Finish(
	ctx context.Context,
	db qrm.DB,
	item *Delivery,
	state string,
	next time.Time,
	detail string,
) error {
	t := table.FivenetDiscordNotificationOutbox
	stmt := t.UPDATE(t.State, t.LeaseToken, t.LeaseUntil, t.NextAttemptAt, t.LastError).
		SET(state, nil, nil, next, detail).
		WHERE(t.ID.EQ(mysql.Int64(item.ID)).AND(t.LeaseToken.EQ(mysql.String(item.Token))))
	_, err := stmt.ExecContext(ctx, db)
	return err
}

// Cleanup removes completed delivery history after its retention period.
func Cleanup(ctx context.Context, db qrm.DB, before time.Time) error {
	t := table.FivenetDiscordNotificationOutbox
	_, err := t.DELETE().
		WHERE(t.State.NOT_EQ(mysql.String("pending")).AND(t.CreatedAt.LT(mysql.TimestampT(before)))).
		LIMIT(1000).
		ExecContext(ctx, db)
	return err
}
