package units

import (
	"testing"

	resourcesaccess "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/access"
	unitsaccess "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/units/access"
	"github.com/stretchr/testify/require"
)

func TestNormalizeUnitAccess(t *testing.T) {
	t.Parallel()

	t.Run("empty access stays empty", func(t *testing.T) {
		t.Parallel()

		out, err := normalizeUnitAccess(&unitsaccess.UnitAccess{})
		require.NoError(t, err)
		require.True(t, out.IsEmpty())
	})
	t.Run("job access is preserved", func(t *testing.T) {
		t.Parallel()

		out, err := normalizeUnitAccess(
			&unitsaccess.UnitAccess{
				Jobs: []*resourcesaccess.JobAccess{{Job: "police", MinimumGrade: 1, Access: 2}},
			},
		)
		require.NoError(t, err)
		require.Len(t, out.GetJobs(), 1)
		require.Equal(t, "police", out.GetJobs()[0].GetJob())
	})
	t.Run("qualification access is preserved", func(t *testing.T) {
		t.Parallel()

		out, err := normalizeUnitAccess(
			&unitsaccess.UnitAccess{
				Qualifications: []*resourcesaccess.QualificationAccess{
					{QualificationId: 9, Access: 2},
				},
			},
		)
		require.NoError(t, err)
		require.Len(t, out.GetQualifications(), 1)
		require.Equal(t, int64(9), out.GetQualifications()[0].GetQualificationId())
	})
	t.Run("user subjects are removed", func(t *testing.T) {
		t.Parallel()

		out, err := normalizeUnitAccess(
			&unitsaccess.UnitAccess{Users: []*resourcesaccess.UserAccess{{UserId: 7, Access: 2}}},
		)
		require.NoError(t, err)
		require.True(t, out.IsEmpty())
	})
}
