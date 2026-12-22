package mstlystcdata

import (
	"slices"
	"strconv"

	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/common"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/jobs"
	permissionsattributes "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/permissions/attributes"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/userinfo"
	permscitizens "github.com/fivenet-app/fivenet/v2026/gen/go/proto/services/citizens/perms"
	"github.com/fivenet-app/fivenet/v2026/pkg/config"
	"github.com/fivenet-app/fivenet/v2026/pkg/config/appconfig"
	"github.com/fivenet-app/fivenet/v2026/pkg/perms"
)

// NotAvailablePlaceholder is used as a fallback label when job info is not available.
// Must be kept in sync with `app/utils/enricher.ts`.
const NotAvailablePlaceholder = "N/A"

type IEnricher interface {
	EnrichJobInfo(user common.IJobInfo)
	EnrichJobInfoNoFallback(usr common.IJobInfo)
	EnrichJobName(usr common.IJobName)
	GetJobByName(job string) *jobs.Job
	LookupJob(job string) (*jobs.Job, error)
	GetHighestJobGrade(job string) (int32, bool)
	GetJobGrade(job string, grade int32) (*jobs.Job, *jobs.JobGrade)
}

// Enricher provides methods to enrich job information for users based on job data and config.
type Enricher struct {
	// jobs is the job data source
	jobs IJobs

	// appCfg is the application configuration provider
	appCfg appconfig.IConfig
	// jobStartIndex is the starting index for job grades
	jobStartIndex int32
}

// NewEnricher creates a new Enricher instance with the given job data and config.
func NewEnricher(jobs IJobs, appCfg appconfig.IConfig, cfg *config.Config) IEnricher {
	return &Enricher{
		jobs: jobs,

		appCfg:        appCfg,
		jobStartIndex: cfg.Game.StartJobGrade,
	}
}

// EnrichJobInfo enriches the job information of an object that implements the common.IJobInfo interface.
// Sets job label and grade label, falling back to N/A and unemployed job if not found.
func (e *Enricher) EnrichJobInfo(usr common.IJobInfo) {
	job, err := e.jobs.Get(usr.GetJob())
	if err == nil {
		usr.SetJobLabel(job.GetLabel())

		gradeIndex := max(usr.GetJobGrade()-e.jobStartIndex, 0)

		if len(job.GetGrades()) > int(gradeIndex) {
			usr.SetJobGradeLabel(job.GetGrades()[gradeIndex].GetLabel())
		} else {
			jg := strconv.FormatInt(int64(usr.GetJobGrade()), 10)
			usr.SetJobGradeLabel(jg)
		}
	} else {
		appCfg := e.appCfg.Get()

		usr.SetJobLabel(NotAvailablePlaceholder)
		usr.SetJob(appCfg.JobInfo.GetUnemployedJob().GetName())
		usr.SetJobGradeLabel(NotAvailablePlaceholder)
		usr.SetJobGrade(appCfg.JobInfo.GetUnemployedJob().GetGrade())
	}
}

// EnrichJobInfoNoFallback enriches the job information of an object that implements the common.IJobInfo interface.
// Sets job label and grade label, in case the job is not found, will only set the labels to N/A and unemployed job.
func (e *Enricher) EnrichJobInfoNoFallback(usr common.IJobInfo) {
	job, err := e.jobs.Get(usr.GetJob())
	if err == nil {
		usr.SetJobLabel(job.GetLabel())

		gradeIndex := max(usr.GetJobGrade()-e.jobStartIndex, 0)

		if len(job.GetGrades()) > int(gradeIndex) {
			usr.SetJobGradeLabel(job.GetGrades()[gradeIndex].GetLabel())
		} else {
			jg := strconv.FormatInt(int64(usr.GetJobGrade()), 10)
			usr.SetJobGradeLabel(jg)
		}
	} else {
		usr.SetJobLabel(NotAvailablePlaceholder)
		usr.SetJobGradeLabel(NotAvailablePlaceholder)
	}
}

// EnrichJobName enriches the job label for an object that implements the common.IJobName interface.
func (e *Enricher) EnrichJobName(usr common.IJobName) {
	job, err := e.jobs.Get(usr.GetJob())
	if err == nil {
		usr.SetJobLabel(job.GetLabel())
	} else {
		usr.SetJobLabel(usr.GetJob())
	}
}

// LookupJob preserves missing-job and underlying store errors for validation.
func (e *Enricher) LookupJob(job string) (*jobs.Job, error) {
	return e.jobs.Get(job)
}

// GetJobByName returns the Job struct for a given job name, or nil if not found.
func (e *Enricher) GetJobByName(job string) *jobs.Job {
	j, err := e.jobs.Get(job)
	if err != nil {
		return nil
	}

	return j
}

// GetHighestJobGrade returns the highest configured grade for a job.
func (e *Enricher) GetHighestJobGrade(job string) (int32, bool) {
	j := e.GetJobByName(job)
	if j == nil || len(j.GetGrades()) == 0 {
		return 0, false
	}

	return j.GetGrades()[len(j.GetGrades())-1].GetGrade(), true
}

// GetJobGrade returns the Job and JobGrade for a given job name and grade, or nil if not found.
func (e *Enricher) GetJobGrade(job string, grade int32) (*jobs.Job, *jobs.JobGrade) {
	j := e.GetJobByName(job)
	if j == nil {
		return nil, nil
	}

	for i := range j.GetGrades() {
		if j.GetGrades()[i].GetGrade() == grade {
			return j, j.GetGrades()[i]
		}
	}

	return nil, nil
}

type IUserAwareEnricher interface {
	IEnricher

	EnrichJobInfoSafe(userInfo *userinfo.UserInfo, usrs ...common.IJobInfo)
	EnrichJobInfoSafeFunc(userInfo *userinfo.UserInfo) func(usr common.IJobInfo)
}

// UserAwareEnricher extends Enricher with permission-aware enrichment for user job info.
type UserAwareEnricher struct {
	IEnricher

	// appCfg is the application configuration provider
	appCfg appconfig.IConfig
	// ps is the permissions provider
	ps perms.Permissions
}

// NewUserAwareEnricher creates a new UserAwareEnricher with the given enricher and permissions.
func NewUserAwareEnricher(
	appCfg appconfig.IConfig,
	enricher IEnricher,
	ps perms.Permissions,
) IUserAwareEnricher {
	return &UserAwareEnricher{
		IEnricher: enricher,

		appCfg: appCfg,
		ps:     ps,
	}
}

// EnrichJobInfoSafe enriches job info for multiple users, applying permission checks for the given userInfo.
func (e *UserAwareEnricher) EnrichJobInfoSafe(
	userInfo *userinfo.UserInfo,
	usrs ...common.IJobInfo,
) {
	enrichFn := e.EnrichJobInfoSafeFunc(userInfo)

	for _, usr := range usrs {
		enrichFn(usr)
	}
}

// EnrichJobInfoSafeFunc returns a function that enriches job info for a user, applying permission checks.
func (e *UserAwareEnricher) EnrichJobInfoSafeFunc(
	userInfo *userinfo.UserInfo,
) func(usr common.IJobInfo) {
	var jobGrades *permissionsattributes.JobGradeList
	if userInfo != nil {
		jobGrades, _ = e.ps.AttrJobGradeList(
			userInfo,
			permscitizens.CitizensService.GetUser.Jobs,
		)
	}
	if jobGrades == nil {
		jobGrades = &permissionsattributes.JobGradeList{
			Jobs:        map[string]int32{},
			FineGrained: false,
			Grades:      map[string]*permissionsattributes.JobGrades{},
		}
	}

	appCfg := e.appCfg.Get()
	publicJobs := appCfg.JobInfo.GetPublicJobs()
	unemployedJob := appCfg.JobInfo.GetUnemployedJob()
	isJobAdmin := userInfo != nil && userInfo.GetJobAdmin()

	return func(usr common.IJobInfo) {
		// Make sure user has permission to see that grade, otherwise "hide" the user's job grade
		ok := jobGrades.HasJobGrade(usr.GetJob(), usr.GetJobGrade())
		if !ok && !isJobAdmin {
			if !slices.Contains(publicJobs, usr.GetJob()) {
				usr.SetJob(unemployedJob.GetName())
				usr.SetJobGrade(unemployedJob.GetGrade())
			} else {
				usr.SetJobGrade(0)
			}
		} else {
			if !ok && !isJobAdmin {
				usr.SetJobGrade(0)
			}
		}

		e.EnrichJobInfo(usr)
	}
}
