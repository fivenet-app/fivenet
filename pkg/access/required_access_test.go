package access

import (
	"errors"
	"testing"

	resourcesaccess "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/access"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/jobs"
	"github.com/fivenet-app/fivenet/v2026/pkg/mstlystcdata"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeAccessSeedsFallbackWhenEmpty(t *testing.T) {
	t.Parallel()

	current := &resourcesaccess.Access{}
	fallback := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{
			{
				Job:          "police",
				MinimumGrade: 3,
				Access:       7,
			},
		},
	}

	out, err := NormalizeAccess(current, nil, fallback, 10)
	require.NoError(t, err)
	require.NotNil(t, out)
	require.Len(t, out.GetJobs(), 1)
	assert.Equal(t, "police", out.GetJobs()[0].GetJob())
	assert.Equal(t, int32(3), out.GetJobs()[0].GetMinimumGrade())
	assert.Equal(t, int32(7), out.GetJobs()[0].GetAccess())
}

func TestNormalizeAccessUsesHighestGradeFallback(t *testing.T) {
	t.Parallel()

	out, err := NormalizeAccess(
		&resourcesaccess.Access{},
		nil,
		&resourcesaccess.Access{Jobs: []*resourcesaccess.JobAccess{{
			Job:          "ambulance",
			MinimumGrade: 16,
			Access:       6,
		}}},
		15,
	)

	require.NoError(t, err)
	require.Len(t, out.GetJobs(), 1)
	assert.Equal(t, "ambulance", out.GetJobs()[0].GetJob())
	assert.Equal(t, int32(16), out.GetJobs()[0].GetMinimumGrade())
}

func TestEnsureJobAccessEntriesMergesWithoutDuplicates(t *testing.T) {
	t.Parallel()

	out := EnsureJobAccessEntries(
		&resourcesaccess.Access{Jobs: []*resourcesaccess.JobAccess{{
			Job:          "ambulance",
			MinimumGrade: 4,
			Access:       2,
		}}},
		&resourcesaccess.JobAccess{Job: "ambulance", MinimumGrade: 4, Access: 6},
		&resourcesaccess.JobAccess{
			Job:          "ambulance",
			MinimumGrade: 16,
			Access:       6,
			Required:     new(true),
		},
	)

	require.Len(t, out.GetJobs(), 2)
	assert.Equal(t, int32(6), out.GetJobs()[0].GetAccess())
	assert.Equal(t, int32(16), out.GetJobs()[1].GetMinimumGrade())
	assert.True(t, out.GetJobs()[1].GetRequired())
}

func TestApplyRequiredAccessOverlayUpgradesExistingEntry(t *testing.T) {
	t.Parallel()

	current := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{
			{
				Job:            "police",
				MinimumGrade:   3,
				Access:         2,
				Required:       new(true),
				RequiredAccess: new(int32(2)),
			},
		},
	}
	required := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{
			{
				Job:            "police",
				MinimumGrade:   3,
				Access:         7,
				Required:       new(true),
				RequiredAccess: new(int32(2)),
			},
		},
	}

	out, err := ApplyRequiredAccessOverlay(current, required, 10)
	require.NoError(t, err)
	require.Len(t, out.GetJobs(), 1)
	assert.True(t, out.GetJobs()[0].GetRequired())
	assert.Equal(t, int32(7), out.GetJobs()[0].GetAccess())
	assert.Equal(t, int32(2), out.GetJobs()[0].GetRequiredAccess())
}

func TestApplyRequiredAccessOverlayInsertsMissingEntry(t *testing.T) {
	t.Parallel()

	current := &resourcesaccess.Access{}
	required := &resourcesaccess.Access{
		Users: []*resourcesaccess.UserAccess{
			{
				UserId:         42,
				Access:         8,
				Required:       new(true),
				RequiredAccess: new(int32(8)),
			},
		},
	}

	out, err := ApplyRequiredAccessOverlay(current, required, 10)
	require.NoError(t, err)
	require.Len(t, out.GetUsers(), 1)
	assert.Equal(t, int32(42), out.GetUsers()[0].GetUserId())
	assert.True(t, out.GetUsers()[0].GetRequired())
	assert.Equal(t, int32(8), out.GetUsers()[0].GetAccess())
	assert.Equal(t, int32(8), out.GetUsers()[0].GetRequiredAccess())
}

func TestNormalizeRequiredAccessFloorsBackfillsMissingFloor(t *testing.T) {
	t.Parallel()

	input := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{
			{
				Job:          "police",
				MinimumGrade: 3,
				Access:       2,
				Required:     new(true),
			},
		},
		Users: []*resourcesaccess.UserAccess{
			{
				UserId:   42,
				Access:   5,
				Required: new(true),
			},
		},
		Qualifications: []*resourcesaccess.QualificationAccess{
			{
				QualificationId: 7,
				Access:          4,
				Required:        new(true),
			},
		},
	}

	out := NormalizeRequiredAccessFloors(input)
	require.NotNil(t, out)
	require.Len(t, out.GetJobs(), 1)
	require.Len(t, out.GetUsers(), 1)
	require.Len(t, out.GetQualifications(), 1)

	assert.Equal(t, int32(2), out.GetJobs()[0].GetRequiredAccess())
	assert.Equal(t, int32(5), out.GetUsers()[0].GetRequiredAccess())
	assert.Equal(t, int32(4), out.GetQualifications()[0].GetRequiredAccess())
}

func TestNormalizeRequiredAccessFloorsClampsBelowFloor(t *testing.T) {
	t.Parallel()

	input := &resourcesaccess.Access{
		Users: []*resourcesaccess.UserAccess{
			{
				UserId:         42,
				Access:         1,
				Required:       new(true),
				RequiredAccess: new(int32(3)),
			},
		},
	}

	out := NormalizeRequiredAccessFloors(input)
	require.NotNil(t, out)
	require.Len(t, out.GetUsers(), 1)
	assert.Equal(t, int32(3), out.GetUsers()[0].GetAccess())
	assert.Equal(t, int32(3), out.GetUsers()[0].GetRequiredAccess())
}

func TestApplyRequiredAccessOverlayClampsAccessToFloor(t *testing.T) {
	t.Parallel()

	floor := int32(2)
	current := &resourcesaccess.Access{
		Qualifications: []*resourcesaccess.QualificationAccess{
			{
				QualificationId: 7,
				Access:          1,
				Required:        new(true),
				RequiredAccess:  &floor,
			},
		},
	}
	required := &resourcesaccess.Access{
		Qualifications: []*resourcesaccess.QualificationAccess{
			{
				QualificationId: 7,
				Access:          2,
				Required:        new(true),
				RequiredAccess:  &floor,
			},
		},
	}

	out, err := ApplyRequiredAccessOverlay(current, required, 10)
	require.NoError(t, err)
	require.Len(t, out.GetQualifications(), 1)
	assert.Equal(t, int32(2), out.GetQualifications()[0].GetAccess())
	assert.Equal(t, int32(2), out.GetQualifications()[0].GetRequiredAccess())
}

func TestNormalizeAccessReturnsLimitErrorWhenRequiredWouldExceedLimit(t *testing.T) {
	t.Parallel()

	current := &resourcesaccess.Access{
		Users: []*resourcesaccess.UserAccess{
			{
				UserId: 1,
				Access: 2,
			},
		},
	}
	required := &resourcesaccess.Access{
		Users: []*resourcesaccess.UserAccess{
			{
				UserId:   2,
				Access:   7,
				Required: new(true),
			},
		},
	}

	out, err := NormalizeAccess(current, required, nil, 1)
	require.Error(t, err)
	require.Nil(t, out)

	var limitErr *AccessEntryLimitError
	require.ErrorAs(t, err, &limitErr)
	assert.Equal(t, "users", limitErr.Kind)
	assert.Equal(t, 1, limitErr.Max)
	assert.Equal(t, 2, limitErr.Actual)
}

func TestSanitizeJobAccessEntriesDropsMissingJobsWithoutMutatingInput(t *testing.T) {
	t.Parallel()

	input := []*resourcesaccess.JobAccess{
		{
			Job:          "police",
			MinimumGrade: 3,
			Access:       2,
		},
		{
			Job:          "ghost",
			MinimumGrade: 1,
			Access:       9,
		},
	}

	jobs := mstlystcdata.NewDummyJobs(map[string]*jobs.Job{
		"police": {
			Name: "police",
			Grades: []*jobs.JobGrade{
				{Grade: 0},
				{Grade: 3},
				{Grade: 5},
			},
		},
	})

	out, err := SanitizeJobAccessEntries(jobs, input)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, "police", out[0].GetJob())
	assert.Equal(t, int32(3), out[0].GetMinimumGrade())
	assert.Equal(t, int32(2), out[0].GetAccess())

	require.Len(t, input, 2)
	assert.Equal(t, "ghost", input[1].GetJob())
}

func TestSanitizeJobAccessEntriesRepairsInvalidGrade(t *testing.T) {
	t.Parallel()

	input := []*resourcesaccess.JobAccess{
		{
			Job:          "police",
			MinimumGrade: 99,
			Access:       2,
		},
	}

	jobs := mstlystcdata.NewDummyJobs(map[string]*jobs.Job{
		"police": {
			Name: "police",
			Grades: []*jobs.JobGrade{
				{Grade: 0},
				{Grade: 3},
			},
		},
	})

	out, err := SanitizeJobAccessEntries(jobs, input)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, int32(3), out[0].GetMinimumGrade())
}

func TestSanitizeAccessJobsDropsStaleJobEntries(t *testing.T) {
	t.Parallel()

	input := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{
			{
				Job:          "ghost",
				MinimumGrade: 1,
				Access:       9,
			},
		},
		Users: []*resourcesaccess.UserAccess{
			{
				UserId:   42,
				Access:   3,
				Required: new(true),
			},
		},
	}

	out, err := SanitizeAccessJobs(mstlystcdata.NewDummyJobs(nil), input)
	require.NoError(t, err)
	require.NotNil(t, out)
	assert.Empty(t, out.GetJobs())
	require.Len(t, out.GetUsers(), 1)
	assert.Equal(t, int32(42), out.GetUsers()[0].GetUserId())
	assert.True(t, out.GetUsers()[0].GetRequired())
}

func TestNormalizeManagedAccessPolicy(t *testing.T) {
	t.Parallel()

	highest := int32(5)
	fallback := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{{Job: "police", MinimumGrade: 3, Access: highest}},
	}
	t.Run("existing other subject", func(t *testing.T) {
		t.Parallel()

		in := &resourcesaccess.Access{
			Users: []*resourcesaccess.UserAccess{{UserId: 7, Access: highest}},
		}
		out, err := NormalizeManagedAccess(in, nil, fallback, 15, highest, 1, 2, 4, 5)
		require.NoError(t, err)
		require.Empty(t, out.GetJobs())
		require.Equal(t, in.GetUsers()[0].GetAccess(), out.GetUsers()[0].GetAccess())
	})
	t.Run("upgrade fallback", func(t *testing.T) {
		t.Parallel()

		in := &resourcesaccess.Access{
			Jobs: []*resourcesaccess.JobAccess{{Job: "police", MinimumGrade: 3, Access: 2}},
		}
		out, err := NormalizeManagedAccess(in, nil, fallback, 15, highest, 1, 2, 4, 5)
		require.NoError(t, err)
		require.Len(t, out.GetJobs(), 1)
		require.Equal(t, highest, out.GetJobs()[0].GetAccess())
		require.Equal(t, int32(2), in.GetJobs()[0].GetAccess())
	})
	t.Run("invalid level", func(t *testing.T) {
		t.Parallel()

		_, err := NormalizeManagedAccess(
			&resourcesaccess.Access{Users: []*resourcesaccess.UserAccess{{UserId: 7, Access: 99}}},
			nil,
			fallback,
			15,
			highest,
			1,
			2,
			4,
			5,
		)
		require.Error(t, err)
	})
	t.Run("limit", func(t *testing.T) {
		t.Parallel()

		_, err := NormalizeManagedAccess(
			&resourcesaccess.Access{Jobs: []*resourcesaccess.JobAccess{{Job: "other", Access: 2}}},
			nil,
			fallback,
			1,
			highest,
			1,
			2,
			4,
			5,
		)
		require.Error(t, err)
	})
}

func TestSanitizeJobAccessEntriesRepairsSparseGrade(t *testing.T) {
	t.Parallel()

	js := mstlystcdata.NewDummyJobs(
		map[string]*jobs.Job{
			"police": {
				Name:   "police",
				Grades: []*jobs.JobGrade{{Grade: 0}, {Grade: 3}, {Grade: 5}},
			},
		},
	)
	out, err := SanitizeJobAccessEntries(
		js,
		[]*resourcesaccess.JobAccess{{Job: "police", MinimumGrade: 1}},
	)
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Equal(t, int32(5), out[0].GetMinimumGrade())
}

type managedTestJobs map[string]*jobs.Job

func (j managedTestJobs) LookupJob(name string) (*jobs.Job, error) {
	if job, ok := j[name]; ok {
		return job, nil
	}
	return nil, jetstream.ErrKeyNotFound
}

type failedJobLookup struct{ err error }

func (j failedJobLookup) Get(string) (*jobs.Job, error) { return nil, j.err }

func TestSanitizeJobAccessEntriesPropagatesLookupFailure(t *testing.T) {
	t.Parallel()

	lookupErr := errors.New("lookup failed")
	_, err := SanitizeJobAccessEntries(
		failedJobLookup{err: lookupErr},
		[]*resourcesaccess.JobAccess{{Job: "police"}},
	)
	require.ErrorIs(t, err, lookupErr)
}

func TestNormalizeManagedAccessWithJobsCleansStaleSubjectsBeforeFallback(t *testing.T) {
	t.Parallel()

	js := managedTestJobs{"police": {Name: "police", Grades: []*jobs.JobGrade{{Grade: 3}}}}
	fallback := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{{Job: "police", MinimumGrade: 3, Access: 5}},
	}
	input := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{{Job: "missing", MinimumGrade: 3, Access: 5}},
	}
	out, err := NormalizeManagedAccessWithJobs(
		js,
		AccessSubjectsAll,
		input,
		nil,
		fallback,
		15,
		5,
		1,
		2,
		4,
		5,
	)
	require.NoError(t, err)
	require.Len(t, out.GetJobs(), 1)
	require.Equal(t, "police", out.GetJobs()[0].GetJob())
	require.Equal(t, "missing", input.GetJobs()[0].GetJob())
}

func TestValidateJobAccessEntriesMissingJobIsNotLookupError(t *testing.T) {
	t.Parallel()

	entries := []*resourcesaccess.JobAccess{{Job: "missing", MinimumGrade: 1}}
	valid, err := ValidateJobAccessEntries(mstlystcdata.NewDummyJobs(nil), &entries, false)
	require.False(t, valid)
	require.NoError(t, err)
}

type failedManagedLookup struct{ err error }

func (j failedManagedLookup) LookupJob(string) (*jobs.Job, error) { return nil, j.err }

func TestNormalizeManagedAccessWithJobsPropagatesLookupFailure(t *testing.T) {
	t.Parallel()

	lookupErr := errors.New("lookup failed")
	in := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{{Job: "police", MinimumGrade: 3, Access: 5}},
	}
	_, err := NormalizeManagedAccessWithJobs(
		failedManagedLookup{err: lookupErr},
		AccessSubjectsAll,
		in,
		nil,
		nil,
		15,
		5,
		1,
		2,
		4,
		5,
	)
	require.ErrorIs(t, err, lookupErr)
	require.Len(t, in.GetJobs(), 1)
}

func TestNormalizeManagedAccessWithJobsRepairsStaleGrade(t *testing.T) {
	t.Parallel()

	js := managedTestJobs{
		"police": {Name: "police", Grades: []*jobs.JobGrade{{Grade: 0}, {Grade: 3}}},
	}
	in := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{{Job: "police", MinimumGrade: 1, Access: 5}},
	}
	out, err := NormalizeManagedAccessWithJobs(
		js,
		AccessSubjectsJobsOnly,
		in,
		nil,
		nil,
		15,
		5,
		1,
		2,
		4,
		5,
	)
	require.NoError(t, err)
	require.Equal(t, int32(3), out.GetJobs()[0].GetMinimumGrade())
	require.Equal(t, int32(1), in.GetJobs()[0].GetMinimumGrade())
}

func TestNormalizeManagedAccessRespectsSubjectTypes(t *testing.T) {
	t.Parallel()

	js := managedTestJobs{"police": {Name: "police", Grades: []*jobs.JobGrade{{Grade: 3}}}}
	fallback := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{{Job: "police", MinimumGrade: 3, Access: 5}},
	}
	cases := []struct {
		name    string
		allowed AccessSubjectTypes
		acl     *resourcesaccess.Access
		valid   bool
	}{
		{
			"jobs only removes user",
			AccessSubjectsJobsOnly,
			&resourcesaccess.Access{Users: []*resourcesaccess.UserAccess{{UserId: 7, Access: 5}}},
			false,
		},
		{
			"jobs only removes qualification",
			AccessSubjectsJobsOnly,
			&resourcesaccess.Access{
				Qualifications: []*resourcesaccess.QualificationAccess{
					{QualificationId: 9, Access: 5},
				},
			},
			false,
		},
		{
			"jobs and users accepts user",
			AccessSubjectsJobsAndUsers,
			&resourcesaccess.Access{Users: []*resourcesaccess.UserAccess{{UserId: 7, Access: 5}}},
			true,
		},
		{
			"jobs and users removes qualification",
			AccessSubjectsJobsAndUsers,
			&resourcesaccess.Access{
				Qualifications: []*resourcesaccess.QualificationAccess{
					{QualificationId: 9, Access: 5},
				},
			},
			false,
		},
		{
			"all accepts qualification",
			AccessSubjectsAll,
			&resourcesaccess.Access{
				Qualifications: []*resourcesaccess.QualificationAccess{
					{QualificationId: 9, Access: 5},
				},
			},
			true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			out, err := NormalizeManagedAccessWithJobs(
				js,
				tc.allowed,
				tc.acl,
				nil,
				fallback,
				15,
				5,
				1,
				2,
				4,
				5,
			)
			if !tc.valid {
				require.NoError(t, err)
				require.Len(t, out.GetJobs(), 1)
				require.Empty(t, out.GetUsers())
				require.Empty(t, out.GetQualifications())
				return
			}
			require.NoError(t, err)
			require.Empty(t, out.GetJobs())
		})
	}
}

func TestNormalizeManagedAccessWithJobsCleansMissingJobWithoutAddingUnneededFallback(t *testing.T) {
	t.Parallel()

	js := managedTestJobs{}
	in := &resourcesaccess.Access{
		Jobs:  []*resourcesaccess.JobAccess{{Job: "missing", MinimumGrade: 1, Access: 5}},
		Users: []*resourcesaccess.UserAccess{{UserId: 7, Access: 5}},
	}
	fallback := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{{Job: "also-missing", MinimumGrade: 3, Access: 5}},
	}
	out, err := NormalizeManagedAccessWithJobs(
		js,
		AccessSubjectsAll,
		in,
		nil,
		fallback,
		15,
		5,
		1,
		2,
		4,
		5,
	)
	require.NoError(t, err)
	require.Empty(t, out.GetJobs())
	require.Len(t, out.GetUsers(), 1)
}

func TestNormalizeManagedAccessWithJobsRejectsMissingFallbackWhenNeeded(t *testing.T) {
	t.Parallel()

	fallback := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{{Job: "missing", MinimumGrade: 3, Access: 5}},
	}
	_, err := NormalizeManagedAccessWithJobs(
		managedTestJobs{},
		AccessSubjectsAll,
		nil,
		nil,
		fallback,
		15,
		5,
		1,
		2,
		4,
		5,
	)
	require.Error(t, err)
}

func TestSanitizeJobAccessEntriesMergesRepairedGrades(t *testing.T) {
	t.Parallel()

	js := mstlystcdata.NewDummyJobs(
		map[string]*jobs.Job{
			"police": {Name: "police", Grades: []*jobs.JobGrade{{Grade: 0}, {Grade: 5}}},
		},
	)
	t.Run("required floor remains separate from higher access", func(t *testing.T) {
		t.Parallel()

		in := []*resourcesaccess.JobAccess{
			{Job: "police", MinimumGrade: 2, Access: 2, Required: new(true)},
			{Job: "police", MinimumGrade: 5, Access: 5},
		}
		out, err := SanitizeJobAccessEntries(js, in)
		require.NoError(t, err)
		require.Len(t, out, 1)
		require.Equal(t, int32(5), out[0].GetMinimumGrade())
		require.Equal(t, int32(5), out[0].GetAccess())
		require.True(t, out[0].GetRequired())
		require.Equal(t, int32(2), out[0].GetRequiredAccess())
		require.Equal(t, int32(2), in[0].GetMinimumGrade())
	})
	t.Run("highest required floor wins", func(t *testing.T) {
		t.Parallel()

		in := []*resourcesaccess.JobAccess{
			{
				Job:            "police",
				MinimumGrade:   2,
				Access:         4,
				Required:       new(true),
				RequiredAccess: new(int32(2)),
			},
			{
				Job:            "police",
				MinimumGrade:   5,
				Access:         5,
				Required:       new(true),
				RequiredAccess: new(int32(4)),
			},
		}
		out, err := SanitizeJobAccessEntries(js, in)
		require.NoError(t, err)
		require.Len(t, out, 1)
		require.Equal(t, int32(4), out[0].GetRequiredAccess())
		require.Equal(t, int32(5), out[0].GetAccess())
	})
	t.Run("blocked and allowed conflict", func(t *testing.T) {
		t.Parallel()

		in := []*resourcesaccess.JobAccess{
			{Job: "police", MinimumGrade: 2, Access: 1},
			{Job: "police", MinimumGrade: 5, Access: 5},
		}
		_, err := SanitizeJobAccessEntries(js, in)
		var conflict *JobAccessConflictError
		require.ErrorAs(t, err, &conflict)
		require.Equal(t, "police", conflict.Job)
		require.Equal(t, int32(5), conflict.Grade)
	})
}

func TestRequiredOverlayKeepsHighestRequiredFloor(t *testing.T) {
	t.Parallel()

	current := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{
			{
				Job:            "police",
				MinimumGrade:   5,
				Access:         5,
				Required:       new(true),
				RequiredAccess: new(int32(2)),
			},
		},
	}
	required := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{
			{
				Job:            "police",
				MinimumGrade:   5,
				Access:         4,
				Required:       new(true),
				RequiredAccess: new(int32(4)),
			},
		},
	}
	out, err := ApplyRequiredAccessOverlay(current, required, 15)
	require.NoError(t, err)
	require.Len(t, out.GetJobs(), 1)
	require.Equal(t, int32(5), out.GetJobs()[0].GetAccess())
	require.Equal(t, int32(4), out.GetJobs()[0].GetRequiredAccess())
}

func TestNormalizeManagedAccessRepairedRequiredOverlay(t *testing.T) {
	t.Parallel()

	js := managedTestJobs{
		"police": {Name: "police", Grades: []*jobs.JobGrade{{Grade: 0}, {Grade: 5}}},
	}
	current := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{{Job: "police", MinimumGrade: 5, Access: 5}},
	}
	t.Run("preserves required floor after repair", func(t *testing.T) {
		t.Parallel()

		required := &resourcesaccess.Access{
			Jobs: []*resourcesaccess.JobAccess{
				{Job: "police", MinimumGrade: 2, Access: 2, Required: new(true)},
			},
		}
		out, err := NormalizeManagedAccessWithJobs(
			js,
			AccessSubjectsJobsOnly,
			current,
			required,
			nil,
			15,
			5,
			1,
			2,
			4,
			5,
		)
		require.NoError(t, err)
		require.Len(t, out.GetJobs(), 1)
		require.Equal(t, int32(5), out.GetJobs()[0].GetAccess())
		require.True(t, out.GetJobs()[0].GetRequired())
		require.Equal(t, int32(2), out.GetJobs()[0].GetRequiredAccess())
	})
	t.Run("rejects blocked and allowed collision", func(t *testing.T) {
		t.Parallel()

		required := &resourcesaccess.Access{
			Jobs: []*resourcesaccess.JobAccess{
				{Job: "police", MinimumGrade: 2, Access: 1, Required: new(true)},
			},
		}
		_, err := NormalizeManagedAccessWithJobs(
			js,
			AccessSubjectsJobsOnly,
			current,
			required,
			nil,
			15,
			5,
			1,
			2,
			4,
			5,
		)
		var conflict *JobAccessConflictError
		require.ErrorAs(t, err, &conflict)
	})
}

func TestSanitizeJobAccessEntriesForDisplayPreservesConflicts(t *testing.T) {
	t.Parallel()

	js := mstlystcdata.NewDummyJobs(
		map[string]*jobs.Job{
			"police": {Name: "police", Grades: []*jobs.JobGrade{{Grade: 0}, {Grade: 5}}},
		},
	)
	in := []*resourcesaccess.JobAccess{
		{Job: "police", MinimumGrade: 2, Access: 1},
		{Job: "police", MinimumGrade: 5, Access: 5},
	}
	out, err := SanitizeJobAccessEntriesForDisplay(js, in)
	require.NoError(t, err)
	require.Len(t, out, 2)
	require.Equal(t, int32(2), out[0].GetMinimumGrade())
	require.Equal(t, int32(1), out[0].GetAccess())
	require.NotSame(t, in[0], out[0])
	_, err = SanitizeJobAccessEntries(js, in)
	var conflict *JobAccessConflictError
	require.ErrorAs(t, err, &conflict)
}

func TestSanitizeAccessPairForDisplayPreservesRepairedOverlayConflict(t *testing.T) {
	t.Parallel()

	js := mstlystcdata.NewDummyJobs(
		map[string]*jobs.Job{
			"police": {Name: "police", Grades: []*jobs.JobGrade{{Grade: 0}, {Grade: 5}}},
		},
	)
	current := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{{Job: "police", MinimumGrade: 5, Access: 5}},
	}
	required := &resourcesaccess.Access{
		Jobs: []*resourcesaccess.JobAccess{
			{Job: "police", MinimumGrade: 2, Access: 1, Required: new(true)},
		},
	}
	displayedCurrent, displayedRequired, err := SanitizeAccessPairForDisplay(js, current, required)
	require.NoError(t, err)
	require.Equal(t, int32(5), displayedCurrent.GetJobs()[0].GetMinimumGrade())
	require.Equal(t, int32(2), displayedRequired.GetJobs()[0].GetMinimumGrade())
	require.Equal(t, int32(1), displayedRequired.GetJobs()[0].GetAccess())
}
