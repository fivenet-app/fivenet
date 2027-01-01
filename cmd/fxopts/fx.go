package fxopts

import (
	"time"

	"github.com/fivenet-app/fivenet/v2026/i18n"
	"github.com/fivenet-app/fivenet/v2026/internal/modules"
	"github.com/fivenet-app/fivenet/v2026/pkg/access"
	"github.com/fivenet-app/fivenet/v2026/pkg/audit"
	"github.com/fivenet-app/fivenet/v2026/pkg/config"
	"github.com/fivenet-app/fivenet/v2026/pkg/config/appconfig"
	"github.com/fivenet-app/fivenet/v2026/pkg/coords/postals"
	"github.com/fivenet-app/fivenet/v2026/pkg/croner"
	"github.com/fivenet-app/fivenet/v2026/pkg/crypt"
	"github.com/fivenet-app/fivenet/v2026/pkg/dbsync"
	dbsyncconfig "github.com/fivenet-app/fivenet/v2026/pkg/dbsync/config"
	dbsynctablemanager "github.com/fivenet-app/fivenet/v2026/pkg/dbsync/tablemanager"
	"github.com/fivenet-app/fivenet/v2026/pkg/demo"
	"github.com/fivenet-app/fivenet/v2026/pkg/discord"
	discordcalendarreminders "github.com/fivenet-app/fivenet/v2026/pkg/discord/calendarreminders"
	"github.com/fivenet-app/fivenet/v2026/pkg/discord/commands"
	discorddmnotifications "github.com/fivenet-app/fivenet/v2026/pkg/discord/dmnotifications"
	"github.com/fivenet-app/fivenet/v2026/pkg/events"
	pkgfilestore "github.com/fivenet-app/fivenet/v2026/pkg/filestore"
	"github.com/fivenet-app/fivenet/v2026/pkg/grpc"
	"github.com/fivenet-app/fivenet/v2026/pkg/grpc/auth"
	"github.com/fivenet-app/fivenet/v2026/pkg/housekeeper"
	"github.com/fivenet-app/fivenet/v2026/pkg/mstlystcdata"
	"github.com/fivenet-app/fivenet/v2026/pkg/notifi"
	"github.com/fivenet-app/fivenet/v2026/pkg/perms"
	propertyregistry "github.com/fivenet-app/fivenet/v2026/pkg/properties"
	propertyevents "github.com/fivenet-app/fivenet/v2026/pkg/properties/events"
	htmlsanitizer "github.com/fivenet-app/fivenet/v2026/pkg/sanitizer/html"
	tiptapsanitizer "github.com/fivenet-app/fivenet/v2026/pkg/sanitizer/tiptap"
	"github.com/fivenet-app/fivenet/v2026/pkg/server"
	"github.com/fivenet-app/fivenet/v2026/pkg/server/admin"
	"github.com/fivenet-app/fivenet/v2026/pkg/server/api"
	"github.com/fivenet-app/fivenet/v2026/pkg/server/filestore"
	"github.com/fivenet-app/fivenet/v2026/pkg/server/icons"
	"github.com/fivenet-app/fivenet/v2026/pkg/server/images"
	"github.com/fivenet-app/fivenet/v2026/pkg/server/oauth2"
	"github.com/fivenet-app/fivenet/v2026/pkg/server/wk"
	"github.com/fivenet-app/fivenet/v2026/pkg/stats"
	"github.com/fivenet-app/fivenet/v2026/pkg/storage"
	"github.com/fivenet-app/fivenet/v2026/pkg/tracker"
	"github.com/fivenet-app/fivenet/v2026/pkg/tracker/manager"
	"github.com/fivenet-app/fivenet/v2026/pkg/updatecheck"
	"github.com/fivenet-app/fivenet/v2026/pkg/userinfo"
	"github.com/fivenet-app/fivenet/v2026/query"
	pbauth "github.com/fivenet-app/fivenet/v2026/services/auth"
	pbcalendar "github.com/fivenet-app/fivenet/v2026/services/calendar"
	pbcentrum "github.com/fivenet-app/fivenet/v2026/services/centrum"
	centrumbot "github.com/fivenet-app/fivenet/v2026/services/centrum/bot"
	centrumconverter "github.com/fivenet-app/fivenet/v2026/services/centrum/converter"
	"github.com/fivenet-app/fivenet/v2026/services/centrum/dispatchers"
	"github.com/fivenet-app/fivenet/v2026/services/centrum/dispatches"
	"github.com/fivenet-app/fivenet/v2026/services/centrum/helpers"
	centrumhousekeeper "github.com/fivenet-app/fivenet/v2026/services/centrum/housekeeper"
	"github.com/fivenet-app/fivenet/v2026/services/centrum/settings"
	"github.com/fivenet-app/fivenet/v2026/services/centrum/units"
	pbcitizens "github.com/fivenet-app/fivenet/v2026/services/citizens"
	pbcompletor "github.com/fivenet-app/fivenet/v2026/services/completor"
	pbdocuments "github.com/fivenet-app/fivenet/v2026/services/documents"
	pbfilestore "github.com/fivenet-app/fivenet/v2026/services/filestore"
	pbjobs "github.com/fivenet-app/fivenet/v2026/services/jobs"
	pblivemap "github.com/fivenet-app/fivenet/v2026/services/livemap"
	pbmailer "github.com/fivenet-app/fivenet/v2026/services/mailer"
	pbnotifications "github.com/fivenet-app/fivenet/v2026/services/notifications"
	pbqualifications "github.com/fivenet-app/fivenet/v2026/services/qualifications"
	pbsettings "github.com/fivenet-app/fivenet/v2026/services/settings"
	pbstats "github.com/fivenet-app/fivenet/v2026/services/stats"
	pbsync "github.com/fivenet-app/fivenet/v2026/services/sync"
	pbvehicles "github.com/fivenet-app/fivenet/v2026/services/vehicles"
	pbwiki "github.com/fivenet-app/fivenet/v2026/services/wiki"
	authstore "github.com/fivenet-app/fivenet/v2026/stores/auth"
	calendarstore "github.com/fivenet-app/fivenet/v2026/stores/calendar"
	citizensstore "github.com/fivenet-app/fivenet/v2026/stores/citizens"
	citizenshydrator "github.com/fivenet-app/fivenet/v2026/stores/citizens/hydrator"
	completorstore "github.com/fivenet-app/fivenet/v2026/stores/completor"
	documentsstore "github.com/fivenet-app/fivenet/v2026/stores/documents"
	jobsstore "github.com/fivenet-app/fivenet/v2026/stores/jobs"
	colleaguehydrator "github.com/fivenet-app/fivenet/v2026/stores/jobs/colleagues/hydrator"
	"github.com/fivenet-app/fivenet/v2026/stores/jobs/usersel"
	livemapstore "github.com/fivenet-app/fivenet/v2026/stores/livemap"
	mailerstore "github.com/fivenet-app/fivenet/v2026/stores/mailer"
	notificationsstore "github.com/fivenet-app/fivenet/v2026/stores/notifications"
	qualificationsstore "github.com/fivenet-app/fivenet/v2026/stores/qualifications"
	settingsstore "github.com/fivenet-app/fivenet/v2026/stores/settings"
	statsstore "github.com/fivenet-app/fivenet/v2026/stores/stats"
	vehiclesstore "github.com/fivenet-app/fivenet/v2026/stores/vehicles"
	wikistore "github.com/fivenet-app/fivenet/v2026/stores/wiki"
	"github.com/microcosm-cc/bluemonday"
	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"
	"go.uber.org/zap"
)

func GetFxBaseOpts(
	startTimeout time.Duration,
	withServer bool,
	withCron bool,
	withConfig bool,
) []fx.Option {
	opts := []fx.Option{
		fx.WithLogger(func(log *zap.Logger) fxevent.Logger {
			l := &fxevent.ZapLogger{Logger: log}
			// Show fx logs only when on debug level
			l.UseLogLevel(zap.DebugLevel)
			l.UseErrorLevel(zap.ErrorLevel)
			return l
		}),
		fx.StartTimeout(startTimeout),
		fx.StopTimeout(DefaultStopTimeout),

		// Base
		admin.Module,
		appconfig.Module,
		audit.Module,
		auth.AuthModule,
		auth.PermsModule,
		auth.TokenMgrModule,
		access.Module,
		fx.Provide(
			propertyregistry.NewDefinitionCache,
			access.NewDocumentsSubjectObjectAccess,
			access.NewDocumentTemplatesSubjectObjectAccess,
			access.NewDocumentStampsSubjectObjectAccess,
			access.NewCalendarSubjectObjectAccess,
			access.NewWikiPageSubjectObjectAccess,
			access.NewCitizenLabelsSubjectObjectAccess,
			access.NewQualificationsSubjectObjectAccess,
			access.NewMailerEmailsSubjectObjectAccess,
			access.NewCentrumUnitsSubjectObjectAccess,
			access.NewJobGroupsSubjectObjectAccess,
		),
		propertyevents.Module,
		centrumbot.Module,
		croner.ExecutorModule,
		croner.HandlersModule,
		croner.SchedulerModule,
		croner.RegistryModule,
		events.Module,
		grpc.ServerModule,
		htmlsanitizer.Module,
		tiptapsanitizer.Module,
		i18n.Module,
		fx.Provide(
			centrumconverter.New,
			dispatchers.New,
			dispatches.New,
			settings.New,
			units.New,
			helpers.New,
		),
		centrumhousekeeper.Module,
		modules.LoggerModule,
		modules.TracerProviderModule,
		perms.Module,
		server.HTTPEngineModule,
		server.HTTPServerModule,
		storage.Module,
		storage.MetricsCollectorModule,
		housekeeper.Module,
		crypt.Module,
		demo.Module,
		updatecheck.Module,
		fx.Provide(stats.NewService),

		// DBSync
		dbsync.Module,
		dbsynctablemanager.Module,
		dbsyncconfig.StateModule,

		userinfo.RetrieverModule,

		pbcitizens.HousekeeperModule,
		pbjobs.HousekeeperModule,
		citizenshydrator.Module,
		pbvehicles.HousekeeperModule,
		pbdocuments.WorkflowModule,
		pkgfilestore.Module,

		// Discord Bot
		discord.SessionModule,
		discord.StateModule,
		discord.BotModule,
		commands.Module,
		fx.Provide(
			commands.AsCommand(commands.NewAbsentCommand),
			commands.AsCommand(commands.NewFivenetCommand),
			commands.AsCommand(commands.NewDebugUserCommand),
			commands.AsCommand(commands.NewHelpCommand),
			commands.AsCommand(commands.NewNotificationsCommand),
			commands.AsCommand(commands.NewStatusCommand),
			commands.AsCommand(commands.NewSyncCommand),
		),

		fx.Provide(
			manager.New,
			mstlystcdata.NewEnricher,
			mstlystcdata.NewUserAwareEnricher,
			mstlystcdata.NewDocumentCategories,
			mstlystcdata.NewJobs,
			mstlystcdata.NewJobsSearch,
			mstlystcdata.NewLaws,
			notifi.New,
			postals.New,
			tracker.New,
			colleaguehydrator.New,

			// HTTP Services
			server.AsService(api.New),
			server.AsService(filestore.New),
			server.AsService(icons.New),
			server.AsService(images.New),
			server.AsService(oauth2.New),
			server.AsService(wk.New),
		),

		// Stores
		fx.Provide(
			authstore.New,
			calendarstore.New,
			citizensstore.New,
			completorstore.New,
			jobsstore.New,
			usersel.New,
			livemapstore.New,
			mailerstore.New,
			notificationsstore.New,
			qualificationsstore.New,
			settingsstore.NewWithCacheAndEvents,
			statsstore.New,
			documentsstore.New,
			vehiclesstore.NewWithCache,
			wikistore.New,
		),

		// GRPC Services and friends
		fx.Provide(
			grpc.AsService(pbauth.NewServer),
			pbcalendar.NewServer,
			pbcalendar.NewBirthdaySyncer,
			discordcalendarreminders.NewWorker,
			discorddmnotifications.New,
			pbcentrum.NewServer,
			grpc.AsService(pbcitizens.NewServer),
			grpc.AsService(pbcompletor.NewServer),
			pbdocuments.NewServer,
			grpc.AsService(pbfilestore.NewServer),
			grpc.AsService(pbjobs.NewServer),
			grpc.AsService(pblivemap.NewServer),
			grpc.AsService(pbmailer.NewServer),
			grpc.AsService(pbnotifications.NewServer),
			pbqualifications.NewServer,
			pbqualifications.NewExamHousekeeper,
			grpc.AsService(pbsettings.NewServer),
			pbsettings.NewCronRegister,
			grpc.AsService(pbstats.NewServer),
			pbsync.NewServer,
			grpc.AsService(pbvehicles.NewServer),
			grpc.AsService(pbwiki.NewServer),
		),

		// Ensure sanitizer instances are created and initialized
		fx.Invoke(func(*bluemonday.Policy) {}),
		fx.Invoke(func(*tiptapsanitizer.Sanitizer) {}),
	}

	if withServer {
		opts = append(opts, fx.Invoke(func(admin.AdminServer) {}))
	}
	if withCron {
		opts = append(opts,
			fx.Invoke(func(croner.IRegistry) {}),
			fx.Invoke(func(*croner.Scheduler) {}),
		)
	}

	if withConfig {
		opts = append(opts,
			config.Module,
			query.Module,
		)
	} else {
		// Don't include query module (for DB connection), provide only the dbsync config and db instance
		opts = append(opts,
			dbsyncconfig.Module,
			fx.Provide(dbsync.NewDB),
		)
	}

	return opts
}
