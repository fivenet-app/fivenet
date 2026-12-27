package qualifications

import (
	"testing"

	resourcesaccess "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/access"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/userinfo"
	"github.com/fivenet-app/fivenet/v2026/pkg/mstlystcdata"
	"github.com/stretchr/testify/require"
)

func TestNormalizeQualificationAccessRemovesUnsupportedSubjects(t *testing.T) {
	t.Parallel()

	s := &Server{enricher: mstlystcdata.NewDummyUserAwareEnricher()}
	user := &userinfo.UserInfo{Job: "police", JobGrade: 1}
	for _, in := range []*resourcesaccess.Access{
		{Users: []*resourcesaccess.UserAccess{{UserId: 7, Access: 6}}},
		{Qualifications: []*resourcesaccess.QualificationAccess{{QualificationId: 9, Access: 6}}},
	} {
		out, err := s.normalizeQualificationAccess(user, 3, in)
		require.NoError(t, err)
		require.Empty(t, out.GetUsers())
		require.Empty(t, out.GetQualifications())
		require.Len(t, out.GetJobs(), 1)
	}
}
