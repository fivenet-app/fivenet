package authstore

import (
	"context"
	"errors"

	accounts "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/accounts"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/jobs"
	jobsprops "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/jobs/props"
	users "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/users"
	"github.com/fivenet-app/fivenet/v2026/pkg/dbutils"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
)

func (s *Store) ListCharacters(
	ctx context.Context,
	accountID int64,
	license string,
) ([]*accounts.Character, error) {
	tUsers := table.FivenetUser.AS("user")
	tUserAccounts := table.FivenetUserAccounts.AS("user_accounts")
	tAvatar := table.FivenetFiles.AS("profile_picture")

	stmt := tUsers.
		SELECT(
			tUsers.ID,
			dbutils.Columns{
				tUsers.ID.AS("user.user_id"),
				tUserAccounts.AccountID,
				tUsers.Identifier,
				tUsers.Job,
				tUsers.JobGrade,
				tUsers.Firstname,
				tUsers.Lastname,
				tUsers.Dateofbirth,
				tUsers.Sex,
				tUsers.Height,
				tUsers.PhoneNumber,
				tUsers.AvatarFileID.AS("user.profile_picture_file_id"),
				tAvatar.FilePath.AS("user.profile_picture"),
				s.customDB.Columns.User.GetVisum(tUsers.Alias()),
				s.customDB.Columns.User.GetPlaytime(tUsers.Alias()),
			}.Get()...,
		).
		FROM(tUsers.
			INNER_JOIN(tUserAccounts,
				tUserAccounts.UserID.EQ(tUsers.ID),
			).
			LEFT_JOIN(tAvatar,
				tAvatar.ID.EQ(tUsers.AvatarFileID),
			),
		).
		WHERE(mysql.AND(
			tUserAccounts.AccountID.EQ(mysql.Int64(accountID)),
			tUsers.DeletedAt.IS_NULL(),
		)).
		ORDER_BY(tUsers.ID).
		LIMIT(10)

	chars := []*accounts.Character{}
	if err := stmt.QueryContext(ctx, s.db, &chars); err != nil {
		return nil, err
	}

	return chars, nil
}

func (s *Store) GetCharacter(
	ctx context.Context,
	charID int32,
) (*users.User, *jobsprops.JobProps, error) {
	tUsers := table.FivenetUser.AS("user")
	tAvatar := table.FivenetFiles.AS("profile_picture")
	tJobProps := table.FivenetJobProps.AS("job_props")
	tLogo := table.FivenetFiles.AS("logo_file")

	stmt := tUsers.
		SELECT(
			tUsers.ID,
			tUsers.ID.AS("user.user_id"),
			tUsers.Identifier,
			tUsers.Job,
			tUsers.JobGrade,
			tUsers.Firstname,
			tUsers.Lastname,
			tUsers.Dateofbirth,
			tUsers.AvatarFileID.AS("user.profile_picture_file_id"),
			tAvatar.FilePath.AS("user.profile_picture"),
			tJobProps.Job,
			tJobProps.UpdatedAt,
			tJobProps.DeletedAt,
			tJobProps.DiscordGuildID,
			tJobProps.LivemapMarkerColor,
			tJobProps.QuickButtons,
			tJobProps.RadioFrequency,
			tJobProps.LogoFileID,
			tLogo.ID,
			tLogo.FilePath,
		).
		FROM(
			tUsers.
				LEFT_JOIN(tJobProps,
					tJobProps.Job.EQ(tUsers.Job),
				).
				LEFT_JOIN(tLogo,
					mysql.AND(
						tLogo.ID.EQ(tJobProps.LogoFileID),
						tLogo.DeletedAt.IS_NULL(),
					),
				).
				LEFT_JOIN(tAvatar,
					tAvatar.ID.EQ(tUsers.AvatarFileID),
				),
		).
		WHERE(mysql.AND(
			tUsers.ID.EQ(mysql.Int32(charID)),
			tUsers.DeletedAt.IS_NULL(),
		)).
		LIMIT(1)

	var dest struct {
		*users.User

		JobProps *jobsprops.JobProps
	}
	if err := stmt.QueryContext(ctx, s.db, &dest); err != nil {
		return nil, nil, err
	}

	jobs, err := s.listCharacterJobs(ctx, charID)
	if err != nil {
		return nil, nil, err
	}
	dest.User.Jobs = jobs

	return dest.User, dest.JobProps, nil
}

// listCharacterJobs returns the game-server-synchronized jobs held by a
// character. The scalar User.Job remains the authoritative primary job; these
// entries are used for session-local work-context selection.
func (s *Store) listCharacterJobs(ctx context.Context, charID int32) ([]*users.UserJob, error) {
	tUserJobs := table.FivenetUserJobs.AS("user_job")

	stmt := tUserJobs.
		SELECT(
			tUserJobs.UserID,
			tUserJobs.Job,
			tUserJobs.Grade,
			tUserJobs.IsPrimary,
		).
		FROM(tUserJobs).
		WHERE(tUserJobs.UserID.EQ(mysql.Int32(charID))).
		ORDER_BY(tUserJobs.IsPrimary.DESC(), tUserJobs.Job.ASC())

	jobs := []*users.UserJob{}
	if err := stmt.QueryContext(ctx, s.db, &jobs); err != nil && !errors.Is(err, qrm.ErrNoRows) {
		return nil, err
	}

	return jobs, nil
}

func (s *Store) GetJobWithProps(
	ctx context.Context,
	jobName string,
) (*jobs.Job, int32, *jobsprops.JobProps, error) {
	tJobs := table.FivenetJobs.AS("job")
	tJobsGrades := table.FivenetJobsGrades.AS("jg")
	tJobProps := table.FivenetJobProps.AS("job_props")
	tFiles := table.FivenetFiles.AS("logo_file")

	stmt := tJobs.
		SELECT(
			tJobs.Name,
			tJobs.Label,
			tJobsGrades.Grade.AS("job_grade"),
			tJobProps.Job,
			tJobProps.UpdatedAt,
			tJobProps.DeletedAt,
			tJobProps.DiscordGuildID,
			tJobProps.LivemapMarkerColor,
			tJobProps.QuickButtons,
			tJobProps.RadioFrequency,
			tJobProps.LogoFileID,
			tFiles.ID,
			tFiles.FilePath,
		).
		FROM(
			tJobs.
				INNER_JOIN(tJobsGrades,
					tJobsGrades.JobName.EQ(tJobs.Name),
				).
				LEFT_JOIN(tJobProps,
					tJobProps.Job.EQ(tJobs.Name),
				).
				LEFT_JOIN(tFiles,
					mysql.AND(
						tFiles.ID.EQ(tJobProps.LogoFileID),
						tFiles.DeletedAt.IS_NULL(),
					),
				),
		).
		WHERE(
			tJobs.Name.EQ(mysql.String(jobName)),
		).
		ORDER_BY(tJobsGrades.Grade.DESC()).
		LIMIT(1)

	var dest struct {
		Job      *jobs.Job
		JobGrade int32 `alias:"job_grade"`
		JobProps *jobsprops.JobProps
	}
	if err := stmt.QueryContext(ctx, s.db, &dest); err != nil {
		return nil, 0, nil, err
	}

	return dest.Job, dest.JobGrade, dest.JobProps, nil
}
