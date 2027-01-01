package dmnotifications

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/diamondburned/arikawa/v3/api"
	"github.com/diamondburned/arikawa/v3/discord"
	"github.com/diamondburned/arikawa/v3/state"
	"github.com/diamondburned/arikawa/v3/utils/httputil"
	pb "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/notifications"
	"github.com/fivenet-app/fivenet/v2026/i18n"
	"github.com/fivenet-app/fivenet/v2026/pkg/config"
	"github.com/fivenet-app/fivenet/v2026/pkg/discord/embeds"
	"github.com/fivenet-app/fivenet/v2026/pkg/discordnotify"
	"github.com/fivenet-app/fivenet/v2026/pkg/userinfo"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	calendarstore "github.com/fivenet-app/fivenet/v2026/stores/calendar"
	notificationsstore "github.com/fivenet-app/fivenet/v2026/stores/notifications"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
	"go.uber.org/fx"
	"go.uber.org/zap"
)

type Params struct {
	fx.In

	LC          fx.Lifecycle
	Logger      *zap.Logger
	DB          *sql.DB
	Config      *config.Config
	Discord     *state.State
	I18n        i18n.Ii18n
	Users       userinfo.UserInfoRetriever
	Calendar    calendarstore.IStore
	Preferences notificationsstore.IStore
}
type Worker struct {
	db                  *sql.DB
	dc                  *state.State
	logger              *zap.Logger
	i18n                i18n.Ii18n
	provider, publicURL string
	retries             int
	delay               time.Duration
	dryRun              bool
	users               userinfo.UserInfoRetriever
	calendar            calendarstore.IStore
	preferences         notificationsstore.IStore
	send                func(discord.UserID, api.SendMessageData) error
}

func New(p Params) *Worker {
	provider := "discord"
	if v := p.Config.OAuth2.GetProviderByType(config.OAuth2ProviderDiscord); v != nil {
		provider = v.Name
	}
	retries := max(0, p.Config.Discord.UserNotifications.Retries)
	delay := time.Duration(p.Config.Discord.UserNotifications.RetryDelaySeconds) * time.Second
	if delay <= 0 {
		delay = time.Minute
	}
	w := &Worker{
		db:          p.DB,
		dc:          p.Discord,
		logger:      p.Logger.Named("discord.dm_notifications"),
		i18n:        p.I18n,
		provider:    provider,
		publicURL:   p.Config.HTTP.PublicURL,
		retries:     retries,
		delay:       delay,
		dryRun:      p.Config.Discord.DryRun,
		users:       p.Users,
		calendar:    p.Calendar,
		preferences: p.Preferences,
	}
	w.send = func(id discord.UserID, message api.SendMessageData) error {
		channel, err := w.dc.CreatePrivateChannel(id)
		if err != nil {
			return err
		}
		_, err = w.dc.SendMessageComplex(channel.ID, message)
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	p.LC.Append(fx.StartHook(func(context.Context) error {
		if !p.Config.Discord.Enabled || !p.Config.Discord.UserNotifications.Enabled || w.dc == nil {
			return nil
		}
		wg.Go(func() {
			ticker := time.NewTicker(5 * time.Second)
			cleanup := time.NewTicker(6 * time.Hour)
			defer ticker.Stop()
			defer cleanup.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if err := w.run(ctx); err != nil {
						w.logger.Warn("discord notification worker failed", zap.Error(err))
					}
				case <-cleanup.C:
					if err := discordnotify.Cleanup(
						ctx,
						w.db,
						time.Now().UTC().Add(-30*24*time.Hour),
					); err != nil {
						w.logger.Warn("discord notification cleanup failed", zap.Error(err))
					}
				}
			}
		})
		return nil
	}))
	p.LC.Append(fx.StopHook(func(context.Context) error {
		cancel()
		wg.Wait()
		return nil
	}))
	return w
}

func (w *Worker) run(ctx context.Context) error {
	for range 50 {
		item, err := discordnotify.Claim(ctx, w.db, time.Now().UTC())
		if err != nil {
			return err
		}
		if item == nil {
			return nil
		}
		if err := w.process(ctx, item); err != nil {
			return err
		}
	}
	return nil
}

func (w *Worker) process(ctx context.Context, item *discordnotify.Delivery) error {
	now := time.Now().UTC()
	finish := func(state, detail string, next time.Time) error {
		return discordnotify.Finish(ctx, w.db, item, state, next, detail)
	}
	if now.After(item.ExpiresAt) {
		return finish("skipped", "expired", now)
	}
	if int(item.Attempts) > w.retries+1 {
		return finish("failed", "attempt limit exceeded", now)
	}
	settings, err := discordnotify.ResolveSettings(ctx, w.db, w.provider, item.DiscordUserID)
	if errors.Is(err, discordnotify.ErrNotLinked) {
		return finish("skipped", "unlinked", now)
	}
	if err != nil {
		return err
	}
	if settings.AccountID != item.AccountID || !settings.Enabled || settings.DND || w.dryRun {
		return finish("skipped", "disabled or paused", now)
	}
	ua := table.FivenetUserAccounts
	var memberships []struct {
		ID int64 `alias:"id"`
	}
	err = ua.SELECT(ua.AccountID.AS("id")).
		WHERE(ua.AccountID.EQ(mysql.Int64(item.AccountID)).AND(ua.UserID.EQ(mysql.Int32(item.UserID)))).
		LIMIT(1).
		QueryContext(ctx, w.db, &memberships)
	if err != nil && !errors.Is(err, qrm.ErrNoRows) {
		return err
	}
	if len(memberships) == 0 {
		return finish("skipped", "character unlinked", now)
	}
	delivery, err := w.preferences.ResolveDelivery(
		ctx,
		item.UserID,
		pb.NotificationCategory(item.Category),
		pb.NotificationKind(item.Kind),
	)
	if err != nil {
		return err
	}
	if !delivery.GetDiscordEnabled() {
		return finish("skipped", "discord preference disabled", now)
	}
	if pb.NotificationKind(
		item.Kind,
	) == pb.NotificationKind_NOTIFICATION_KIND_CALENDAR_ENTRY_REMINDER {
		allowed, err := w.reminderStillValid(ctx, item)
		if err != nil {
			return err
		}
		if !allowed {
			return finish("skipped", "appointment no longer available", now)
		}
	}
	snowflake, err := discord.ParseSnowflake(item.DiscordUserID)
	if err != nil {
		return finish("failed", "invalid discord user id", now)
	}
	err = w.send(discord.UserID(snowflake), w.message(item))
	if err == nil {
		return finish("sent", "", time.Now().UTC())
	}
	if isPermanent(err) || int(item.Attempts) > w.retries {
		return finish("failed", "discord delivery failed", time.Now().UTC())
	}
	return finish("pending", "discord delivery failed", time.Now().UTC().Add(w.delay))
}

// Reuse the calendar's visibility and occurrence RSVP logic at send time.
func (w *Worker) reminderStillValid(
	ctx context.Context,
	item *discordnotify.Delivery,
) (bool, error) {
	if item.EntityID == nil || item.OccurrenceKey == nil || item.EventStart == nil {
		return false, nil
	}
	user, err := w.users.GetUserInfo(ctx, item.UserID)
	if err != nil {
		return false, err
	}
	entries, err := w.calendar.GetUpcomingEntries(
		ctx,
		user,
		calendarstore.GetUpcomingEntriesOptions{Seconds: 1800},
	)
	if err != nil {
		return false, err
	}
	for _, entry := range w.calendar.FilterUpcomingCalendarEntries(entries, user) {
		// Occurrence keys encode start times in whole seconds.
		if entry.GetId() == *item.EntityID &&
			entry.GetOccurrence().GetKey() == *item.OccurrenceKey &&
			!entry.GetClosed() &&
			entry.GetStartTime() != nil &&
			entry.GetStartTime().AsTime().Unix() == item.EventStart.Unix() {
			return true, nil
		}
	}
	return false, nil
}

func isPermanent(err error) bool {
	var httpErr *httputil.HTTPError
	return errors.As(err, &httpErr) && httpErr.Status >= 400 && httpErr.Status < 500 &&
		httpErr.Status != 429 &&
		httpErr.Status != 408
}

func (w *Worker) message(item *discordnotify.Delivery) api.SendMessageData {
	t := w.i18n.Translator(w.i18n.GetFallbackLanguage())
	category := pb.NotificationCategory(item.Category)
	kind := pb.NotificationKind(item.Kind)
	key, path := "general", "/"
	switch category {
	case pb.NotificationCategory_NOTIFICATION_CATEGORY_CALENDAR:
		key, path = "calendar", "/calendar"
	case pb.NotificationCategory_NOTIFICATION_CATEGORY_DOCUMENT:
		key, path = "document", "/documents"
	case pb.NotificationCategory_NOTIFICATION_CATEGORY_MAILER:
		key, path = "mail", "/mail"
	case pb.NotificationCategory_NOTIFICATION_CATEGORY_JOBS:
		key, path = "jobs", "/jobs/groups"
	case pb.NotificationCategory_NOTIFICATION_CATEGORY_QUALIFICATIONS:
		key, path = "qualifications", "/qualifications"
	}
	switch kind {
	case pb.NotificationKind_NOTIFICATION_KIND_CALENDAR_ENTRY_SHARED:
		key = "calendar_shared"
	case pb.NotificationKind_NOTIFICATION_KIND_CALENDAR_ENTRY_REMINDER:
		key = "calendar_reminder"
	case pb.NotificationKind_NOTIFICATION_KIND_DOCUMENT_APPROVAL_ASSIGNED:
		key = "document_approval"
	case pb.NotificationKind_NOTIFICATION_KIND_DOCUMENT_REQUEST_CREATED:
		key = "document_request"
	case pb.NotificationKind_NOTIFICATION_KIND_DOCUMENT_REQUEST_DECIDED:
		key = "document_decided"
	case pb.NotificationKind_NOTIFICATION_KIND_DOCUMENT_REQUEST_CANCELLED:
		key = "document_cancelled"
	case pb.NotificationKind_NOTIFICATION_KIND_DOCUMENT_RELATION_MENTIONED:
		key = "document_mentioned"
	case pb.NotificationKind_NOTIFICATION_KIND_DOCUMENT_ACCESS_GRANTED:
		key = "document_access"
	case pb.NotificationKind_NOTIFICATION_KIND_MAILER_MESSAGE_RECEIVED:
		key = "mail"
	case pb.NotificationKind_NOTIFICATION_KIND_JOBS_GROUP_LEADERSHIP_ADDED,
		pb.NotificationKind_NOTIFICATION_KIND_JOBS_GROUP_LEADERSHIP_REMOVED,
		pb.NotificationKind_NOTIFICATION_KIND_JOBS_GROUP_MEMBER_ADDED,
		pb.NotificationKind_NOTIFICATION_KIND_JOBS_GROUP_MEMBER_REMOVED:
		key = "jobs"
	case pb.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_RESULT_UPDATED,
		pb.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_RESULT_DELETED:
		key = "qualification_result"
	case pb.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_REQUEST_UPDATED,
		pb.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_REQUEST_ACCEPTED,
		pb.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_REQUEST_DENIED,
		pb.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_REQUEST_DELETED:
		key = "qualification_request"
	}
	desc := t("discord.notifications."+key+".description", nil)
	if item.EventStart != nil {
		desc += fmt.Sprintf("\n<t:%d:F> (<t:%d:R>)", item.EventStart.Unix(), item.EventStart.Unix())
	}
	dest := strings.TrimRight(w.publicURL, "/") + path
	if parsed, err := url.Parse(
		dest,
	); err != nil || parsed.Host == "" ||
		(parsed.Scheme != "https" && parsed.Scheme != "http") {
		dest = w.publicURL
	}
	return api.SendMessageData{
		Embeds: []discord.Embed{
			{
				Type:        discord.NormalEmbed,
				Title:       t("discord.notifications."+key+".title", nil),
				Description: desc,
				Color:       embeds.ColorInfo,
				Author:      embeds.EmbedAuthor,
				Footer:      embeds.EmbedFooterFiveNet,
			},
		},
		Components: discord.Components(
			&discord.ActionRowComponent{
				&discord.ButtonComponent{
					Label: t("discord.notifications.open", nil),
					Style: discord.LinkButtonStyle(dest),
				},
			},
		),
	}
}
