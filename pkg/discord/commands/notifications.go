package commands

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/diamondburned/arikawa/v3/api"
	"github.com/diamondburned/arikawa/v3/api/cmdroute"
	"github.com/diamondburned/arikawa/v3/discord"
	"github.com/diamondburned/arikawa/v3/utils/json/option"
	"github.com/fivenet-app/fivenet/v2026/i18n"
	"github.com/fivenet-app/fivenet/v2026/pkg/accountnotifications"
	"github.com/fivenet-app/fivenet/v2026/pkg/config"
	"github.com/fivenet-app/fivenet/v2026/pkg/discordnotify"
	"github.com/fivenet-app/fivenet/v2026/pkg/events"
	"go.uber.org/zap"
)

type NotificationsCommand struct {
	db       *sql.DB
	js       *events.JSWrapper
	i18n     i18n.Ii18n
	provider string
}

func NewNotificationsCommand(p CommandParams) (Command, error) {
	if !p.Cfg.Discord.UserNotifications.Enabled {
		return nil, nil
	}
	provider := "discord"
	if v := p.Cfg.OAuth2.GetProviderByType(config.OAuth2ProviderDiscord); v != nil {
		provider = v.Name
	}
	return &NotificationsCommand{db: p.DB, js: p.JS, i18n: p.I18n, provider: provider}, nil
}

func (c *NotificationsCommand) RegisterCommand(router *cmdroute.Router) api.CreateCommandData {
	tr := newCommandLocalizer(c.i18n, "discord.commands.notifications")
	router.Add("notifications", c)
	choices := []discord.StringChoice{}
	for _, action := range []string{"enable", "disable", "pause", "resume", "status"} {
		choices = append(
			choices,
			discord.StringChoice{
				Name:              tr.text(action),
				NameLocalizations: tr.localizations(action),
				Value:             action,
			},
		)
	}
	return api.CreateCommandData{
		Type:                     discord.ChatInputCommand,
		Name:                     "notifications",
		Description:              tr.text("desc"),
		DescriptionLocalizations: tr.localizations("desc"),
		Options: []discord.CommandOption{
			&discord.StringOption{
				OptionName:  "action",
				Description: tr.text("action"),
				Choices:     choices,
				Required:    true,
			},
		},
	}
}

func (c *NotificationsCommand) HandleCommand(
	ctx context.Context,
	cmd cmdroute.CommandData,
) *api.InteractionResponseData {
	t := c.i18n.Translator(string(cmd.Event.Locale))
	respond := func(key string) *api.InteractionResponseData {
		msg := t("discord.commands.notifications."+key, nil)
		return &api.InteractionResponseData{
			Content: option.NewNullableString(msg),
			Flags:   discord.EphemeralMessage,
		}
	}
	if cmd.Event.GuildID.IsValid() {
		return respond("dm_only")
	}
	if len(cmd.Options) == 0 {
		return respond("failed")
	}
	settings, err := discordnotify.ResolveSettings(
		ctx,
		c.db,
		c.provider,
		cmd.Event.SenderID().String(),
	)
	if errors.Is(err, discordnotify.ErrNotLinked) {
		return respond("not_linked")
	}
	if err != nil {
		return respond("failed")
	}
	action := strings.Trim(cmd.Options[0].Value.String(), "\"")
	if action == "status" {
		switch {
		case !settings.Enabled:
			return respond("status_disabled")
		case settings.DND:
			return respond("status_paused")
		default:
			return respond("status_enabled")
		}
	}
	if action != "enable" && action != "disable" && action != "pause" && action != "resume" {
		return respond("failed")
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return respond("failed")
	}
	defer tx.Rollback()
	if action == "enable" || action == "disable" {
		err = discordnotify.SetControl(ctx, tx, settings.AccountID, "enabled", action == "enable")
	} else {
		err = discordnotify.SetControl(ctx, tx, settings.AccountID, "dnd", action == "pause")
	}
	if err == nil && (action == "disable" || action == "pause") {
		err = discordnotify.CancelPending(ctx, tx, settings.AccountID)
	}
	if err != nil {
		return respond("failed")
	}
	updated, err := accountnotifications.Get(ctx, tx, settings.AccountID)
	if err != nil {
		return respond("failed")
	}
	if err := tx.Commit(); err != nil {
		return respond("failed")
	}
	publishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := accountnotifications.Publish(
		publishCtx,
		c.js,
		settings.AccountID,
		updated,
	); err != nil {
		zap.L().Warn("failed to publish account notification settings", zap.Error(err))
	}
	return respond(action + "_done")
}
