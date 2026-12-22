package access

import (
	"errors"
	"fmt"
	"slices"

	resourcesaccess "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/access"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/jobs"
	"github.com/nats-io/nats.go/jetstream"
)

type jobGetter interface {
	Get(job string) (*jobs.Job, error)
}

func ValidateJobAccessEntries(
	js jobGetter,
	in *[]*resourcesaccess.JobAccess,
	fixEntries bool,
) (bool, error) {
	if js == nil {
		return true, nil
	}

	jobMap := make(map[string]*jobs.Job)
	valid := true
	var lookupErr error
	*in = slices.DeleteFunc(*in, func(ja *resourcesaccess.JobAccess) bool {
		if !valid {
			return false
		}

		if ja.GetJob() == "" || ja.GetMinimumGrade() < 0 {
			return true
		}

		j, ok := jobMap[ja.GetJob()]
		if !ok {
			var err error
			j, err = js.Get(ja.GetJob())
			if err != nil {
				if errors.Is(err, jetstream.ErrKeyNotFound) {
					if !fixEntries {
						valid = false
					}
					return true
				}

				valid = false
				lookupErr = fmt.Errorf("looking up job %q: %w", ja.GetJob(), err)
				return true
			}

			jobMap[ja.GetJob()] = j
		}

		jgs := j.GetGrades()
		if !slices.ContainsFunc(jgs, func(g *jobs.JobGrade) bool {
			return g.GetGrade() == ja.GetMinimumGrade()
		}) {
			if fixEntries {
				if len(jgs) == 0 {
					return true
				}

				jg := jgs[len(jgs)-1]
				ja.SetMinimumGrade(jg.GetGrade())
				return false
			}

			valid = false
			return true
		}

		return false
	})

	return valid, lookupErr
}
