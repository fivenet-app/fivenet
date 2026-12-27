package access

import (
	"errors"
	"fmt"

	resourcesaccess "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/access"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/jobs"
	"google.golang.org/protobuf/proto"
)

type AccessEntryLimitError struct {
	Kind   string
	Max    int
	Actual int
}

func (e AccessEntryLimitError) Error() string {
	return fmt.Sprintf("%s access entries exceed max %d (got %d)", e.Kind, e.Max, e.Actual)
}

func CloneAccess(in *resourcesaccess.Access) *resourcesaccess.Access {
	if in == nil {
		return &resourcesaccess.Access{}
	}

	return &resourcesaccess.Access{
		Jobs:           cloneJobAccessEntries(in.GetJobs()),
		Users:          cloneUserAccessEntries(in.GetUsers()),
		Qualifications: cloneQualificationAccessEntries(in.GetQualifications()),
	}
}

// HighestJobGrade returns the highest configured grade for a job.
func HighestJobGrade(job *jobs.Job) (int32, bool) {
	if job == nil || len(job.GetGrades()) == 0 {
		return 0, false
	}

	return job.GetGrades()[len(job.GetGrades())-1].GetGrade(), true
}

// EnsureJobAccessEntries adds the supplied job access entries without creating
// duplicate job/minimum-grade entries. Existing entries are upgraded when the
// supplied access is higher. Required entries remain required.
func EnsureJobAccessEntries(
	current *resourcesaccess.Access,
	entries ...*resourcesaccess.JobAccess,
) *resourcesaccess.Access {
	out := CloneAccess(current)
	indexByKey := make(map[string]int, len(out.GetJobs()))
	for i, entry := range out.GetJobs() {
		indexByKey[subjectJobAccessKey(entry.GetJob(), entry.GetMinimumGrade())] = i
	}

	for _, entry := range entries {
		if entry == nil {
			continue
		}

		key := subjectJobAccessKey(entry.GetJob(), entry.GetMinimumGrade())
		if idx, ok := indexByKey[key]; ok {
			if out.GetJobs()[idx].GetAccess() < entry.GetAccess() {
				out.GetJobs()[idx].SetAccess(entry.GetAccess())
			}
			if entry.GetRequired() {
				out.GetJobs()[idx].SetRequired(true)
			}
			continue
		}

		cloned := cloneJobAccessEntry(entry)
		out.Jobs = append(out.Jobs, cloned)
		indexByKey[key] = len(out.GetJobs()) - 1
	}

	return out
}

func NormalizeAccess(
	current *resourcesaccess.Access,
	required *resourcesaccess.Access,
	fallback *resourcesaccess.Access,
	maxEntries int,
) (*resourcesaccess.Access, error) {
	out, err := ApplyRequiredAccessOverlay(current, required, maxEntries)
	if err != nil {
		return nil, err
	}

	return EnsureMinimumAccess(out, fallback, maxEntries)
}

// AccessSubjectTypes defines which subject kinds a resource accepts in its ACL.
type AccessSubjectTypes uint8

const (
	AccessSubjectJobs AccessSubjectTypes = 1 << iota
	AccessSubjectUsers
	AccessSubjectQualifications
	AccessSubjectsJobsOnly              = AccessSubjectJobs
	AccessSubjectsJobsAndUsers          = AccessSubjectJobs | AccessSubjectUsers
	AccessSubjectsJobsAndQualifications = AccessSubjectJobs | AccessSubjectQualifications
	AccessSubjectsAll                   = AccessSubjectJobs | AccessSubjectUsers | AccessSubjectQualifications
)

// ValidateAccessSubjectTypes rejects unsupported subjects rather than silently
// dropping them or letting them satisfy the highest-access requirement.
func ValidateAccessSubjectTypes(acl *resourcesaccess.Access, allowed AccessSubjectTypes) error {
	if allowed&AccessSubjectJobs == 0 && len(acl.GetJobs()) > 0 {
		return errors.New("job access subjects are not supported")
	}
	if allowed&AccessSubjectUsers == 0 && len(acl.GetUsers()) > 0 {
		return errors.New("user access subjects are not supported")
	}
	if allowed&AccessSubjectQualifications == 0 && len(acl.GetQualifications()) > 0 {
		return errors.New("qualification access subjects are not supported")
	}
	return nil
}

// RemoveUnsupportedAccessSubjects drops legacy subject kinds not supported by the resource.
func RemoveUnsupportedAccessSubjects(
	in *resourcesaccess.Access,
	allowed AccessSubjectTypes,
) *resourcesaccess.Access {
	if in == nil {
		return nil
	}
	out := CloneAccess(in)
	if allowed&AccessSubjectJobs == 0 {
		out.Jobs = nil
	}
	if allowed&AccessSubjectUsers == 0 {
		out.Users = nil
	}
	if allowed&AccessSubjectQualifications == 0 {
		out.Qualifications = nil
	}
	return out
}

// NormalizeManagedAccessWithJobs removes stale job subjects and repairs stale
// grades before enforcing the managed ACL policy. Store failures are returned;
// unsupported subject kinds are removed. The fallback is cleaned only when
// needed, so an unrelated fallback cannot invalidate an existing manager.
func NormalizeManagedAccessWithJobs(
	js interface {
		LookupJob(string) (*jobs.Job, error)
	},
	subjects AccessSubjectTypes,
	current, required, fallback *resourcesaccess.Access,
	maxEntries int,
	highest int32,
	allowed ...int32,
) (*resourcesaccess.Access, error) {
	current = RemoveUnsupportedAccessSubjects(current, subjects)
	required = RemoveUnsupportedAccessSubjects(required, subjects)
	fallback = RemoveUnsupportedAccessSubjects(fallback, subjects)
	if js == nil && (len(current.GetJobs()) > 0 || len(required.GetJobs()) > 0) {
		return nil, errors.New("job data unavailable")
	}
	getter := managedJobGetter{source: js}
	cleanCurrent, currentOrigins, err := sanitizeAccessJobsWithOrigins(getter, current)
	if err != nil {
		return nil, err
	}
	cleanRequired, requiredOrigins, err := sanitizeAccessJobsWithOrigins(getter, required)
	if err != nil {
		return nil, err
	}
	if err := checkRepairedOverlayConflicts(
		cleanCurrent,
		cleanRequired,
		currentOrigins,
		requiredOrigins,
	); err != nil {
		return nil, err
	}
	out, err := ApplyRequiredAccessOverlay(cleanCurrent, cleanRequired, 0)
	if err != nil {
		return nil, err
	}
	hasHighest := false
	for _, e := range out.GetJobs() {
		hasHighest = hasHighest || e.GetAccess() == highest
	}
	for _, e := range out.GetUsers() {
		hasHighest = hasHighest || e.GetAccess() == highest
	}
	for _, e := range out.GetQualifications() {
		hasHighest = hasHighest || e.GetAccess() == highest
	}
	if !hasHighest && len(fallback.GetJobs()) > 0 {
		if js == nil {
			return nil, errors.New("job data unavailable")
		}
		fallback, err = SanitizeAccessJobs(getter, fallback)
		if err != nil {
			return nil, err
		}
	}
	return NormalizeManagedAccess(out, nil, fallback, maxEntries, highest, allowed...)
}

type managedJobGetter struct {
	source interface {
		LookupJob(string) (*jobs.Job, error)
	}
}

func (g managedJobGetter) Get(job string) (*jobs.Job, error) { return g.source.LookupJob(job) }

// NormalizeManagedAccess enforces the save-time ACL policy: after required grants
// are applied, at least one supported subject must have the resource's highest
// access level. A valid existing grant satisfies the policy regardless of subject;
// otherwise the fallback is merged or upgraded. Callers must skip this function
// for omitted ACL updates and for optional ACLs such as dispatch units. Required
// grants are independent of this minimum and are always preserved.
func NormalizeManagedAccess(
	current, required, fallback *resourcesaccess.Access,
	maxEntries int,
	highest int32,
	allowed ...int32,
) (*resourcesaccess.Access, error) {
	valid := func(level int32) bool {
		for _, v := range allowed {
			if v == level {
				return true
			}
		}
		return false
	}
	validate := func(a *resourcesaccess.Access) (bool, error) {
		found := false
		jobs := map[string]bool{}
		users := map[int32]bool{}
		qualifications := map[int64]bool{}
		for _, e := range a.GetJobs() {
			if e == nil || e.GetJob() == "" || e.GetMinimumGrade() < 0 || !valid(e.GetAccess()) ||
				(e.HasRequiredAccess() && !valid(e.GetRequiredAccess())) {
				return false, errors.New("invalid job access entry")
			}
			key := subjectJobAccessKey(e.GetJob(), e.GetMinimumGrade())
			if jobs[key] {
				return false, errors.New("duplicate job access entry")
			}
			jobs[key] = true
			found = found || e.GetAccess() == highest
		}
		for _, e := range a.GetUsers() {
			if e == nil || e.GetUserId() <= 0 || !valid(e.GetAccess()) ||
				(e.HasRequiredAccess() && !valid(e.GetRequiredAccess())) {
				return false, errors.New("invalid user access entry")
			}
			if users[e.GetUserId()] {
				return false, errors.New("duplicate user access entry")
			}
			users[e.GetUserId()] = true
			found = found || e.GetAccess() == highest
		}
		for _, e := range a.GetQualifications() {
			if e == nil || e.GetQualificationId() <= 0 || !valid(e.GetAccess()) ||
				(e.HasRequiredAccess() && !valid(e.GetRequiredAccess())) {
				return false, errors.New("invalid qualification access entry")
			}
			if qualifications[e.GetQualificationId()] {
				return false, errors.New("duplicate qualification access entry")
			}
			qualifications[e.GetQualificationId()] = true
			found = found || e.GetAccess() == highest
		}
		return found, nil
	}
	if _, err := validate(current); err != nil {
		return nil, err
	}
	out, err := ApplyRequiredAccessOverlay(current, required, 0)
	if err != nil {
		return nil, err
	}
	hasHighest, err := validate(out)
	if err != nil {
		return nil, err
	}
	if !hasHighest {
		if fallback == nil {
			return nil, errors.New("no highest-level access grant or fallback")
		}
		// Merge a fallback without marking it required or duplicating a subject.
		if len(fallback.GetJobs()) > 0 {
			e := fallback.GetJobs()[0]
			if e == nil || e.GetJob() == "" || e.GetMinimumGrade() < 0 || e.GetAccess() != highest {
				return nil, errors.New("invalid highest-level fallback")
			}
			out = EnsureJobAccessEntries(out, e)
		} else if len(fallback.GetUsers()) > 0 {
			e := fallback.GetUsers()[0]
			if e == nil || e.GetUserId() <= 0 || e.GetAccess() != highest {
				return nil, errors.New("invalid highest-level fallback")
			}
			found := false
			for _, existing := range out.Users {
				if existing.GetUserId() == e.GetUserId() {
					existing.SetAccess(highest)
					found = true
					break
				}
			}
			if !found {
				out.Users = append(out.Users, cloneUserAccessEntry(e))
			}
		} else {
			return nil, errors.New("no highest-level access fallback")
		}
	}
	if err := validateAccessLimit(out, maxEntries); err != nil {
		return nil, err
	}
	return out, nil
}

// SanitizeJobAccessEntriesForDisplay preserves the original entries when grade
// repair finds a deny/allow conflict, so a user can load and resolve it. Save
// paths must use SanitizeJobAccessEntries and return the conflict instead.
func SanitizeJobAccessEntriesForDisplay(
	js jobGetter,
	entries []*resourcesaccess.JobAccess,
) ([]*resourcesaccess.JobAccess, error) {
	out, err := SanitizeJobAccessEntries(js, entries)
	var conflict *JobAccessConflictError
	if errors.As(err, &conflict) {
		return cloneJobAccessEntries(entries), nil
	}
	return out, err
}

// SanitizeAccessJobsForDisplay is the access-object counterpart of the display helper.
func SanitizeAccessJobsForDisplay(
	js jobGetter,
	in *resourcesaccess.Access,
) (*resourcesaccess.Access, error) {
	out := CloneAccess(in)
	jobs, err := SanitizeJobAccessEntriesForDisplay(js, out.GetJobs())
	if err != nil {
		return nil, err
	}
	out.Jobs = jobs
	return out, nil
}

// SanitizeAccessPairForDisplay preserves original grades on either kind of
// repair conflict, including conflicts between current and required entries.
func SanitizeAccessPairForDisplay(
	js jobGetter,
	current, required *resourcesaccess.Access,
) (*resourcesaccess.Access, *resourcesaccess.Access, error) {
	cleanCurrent, currentOrigins, err := sanitizeAccessJobsWithOrigins(js, current)
	var conflict *JobAccessConflictError
	if errors.As(err, &conflict) {
		return CloneAccess(current), CloneAccess(required), nil
	}
	if err != nil {
		return nil, nil, err
	}
	cleanRequired, requiredOrigins, err := sanitizeAccessJobsWithOrigins(js, required)
	if errors.As(err, &conflict) {
		return CloneAccess(current), CloneAccess(required), nil
	}
	if err != nil {
		return nil, nil, err
	}
	if err := checkRepairedOverlayConflicts(
		cleanCurrent,
		cleanRequired,
		currentOrigins,
		requiredOrigins,
	); err != nil {
		if errors.As(err, &conflict) {
			return CloneAccess(current), CloneAccess(required), nil
		}
		return nil, nil, err
	}
	return cleanCurrent, cleanRequired, nil
}

type jobAccessOrigins map[string]map[string]bool

func SanitizeJobAccessEntries(
	js jobGetter,
	entries []*resourcesaccess.JobAccess,
) ([]*resourcesaccess.JobAccess, error) {
	out, _, err := sanitizeJobAccessEntriesWithOrigins(js, entries)
	return out, err
}

func sanitizeJobAccessEntriesWithOrigins(
	js jobGetter,
	entries []*resourcesaccess.JobAccess,
) ([]*resourcesaccess.JobAccess, jobAccessOrigins, error) {
	sanitized := cloneJobAccessEntries(entries)
	originalKeys := make(map[*resourcesaccess.JobAccess]string, len(sanitized))
	for _, entry := range sanitized {
		originalKeys[entry] = subjectJobAccessKey(entry.GetJob(), entry.GetMinimumGrade())
	}
	if _, err := ValidateJobAccessEntries(js, &sanitized, true); err != nil {
		return nil, nil, err
	}
	origins := make(jobAccessOrigins)
	for _, entry := range sanitized {
		key := subjectJobAccessKey(entry.GetJob(), entry.GetMinimumGrade())
		if origins[key] == nil {
			origins[key] = make(map[string]bool)
		}
		origins[key][originalKeys[entry]] = true
	}
	out, err := mergeRepairedJobAccess(sanitized, originalKeys)
	return out, origins, err
}

func sanitizeAccessJobsWithOrigins(
	js jobGetter,
	in *resourcesaccess.Access,
) (*resourcesaccess.Access, jobAccessOrigins, error) {
	out := CloneAccess(in)
	jobs, origins, err := sanitizeJobAccessEntriesWithOrigins(js, out.GetJobs())
	if err != nil {
		return nil, nil, err
	}
	out.Jobs = jobs
	return out, origins, nil
}

// A required overlay normally resolves entries at the same original grade. If
// repair makes different grades collide, a deny/allow conflict needs review.
func checkRepairedOverlayConflicts(
	current, required *resourcesaccess.Access,
	currentOrigins, requiredOrigins jobAccessOrigins,
) error {
	const blockedAccess = int32(1)
	byKey := make(map[string]*resourcesaccess.JobAccess, len(current.GetJobs()))
	for _, e := range current.GetJobs() {
		byKey[subjectJobAccessKey(e.GetJob(), e.GetMinimumGrade())] = e
	}
	for _, e := range required.GetJobs() {
		if !e.GetRequired() {
			continue
		}
		key := subjectJobAccessKey(e.GetJob(), e.GetMinimumGrade())
		other := byKey[key]
		if other == nil ||
			(other.GetAccess() == blockedAccess) == (e.GetAccess() == blockedAccess) {
			continue
		}
		for currentKey := range currentOrigins[key] {
			for requiredKey := range requiredOrigins[key] {
				if currentKey != requiredKey {
					return &JobAccessConflictError{Job: e.GetJob(), Grade: e.GetMinimumGrade()}
				}
			}
		}
	}
	return nil
}

// mergeRepairedJobAccess combines entries only when grade repair made distinct
// subjects identical. Existing duplicates remain invalid to the caller.
func mergeRepairedJobAccess(
	entries []*resourcesaccess.JobAccess,
	original map[*resourcesaccess.JobAccess]string,
) ([]*resourcesaccess.JobAccess, error) {
	const blockedAccess = int32(1) // All supported ACL enums use 1 for BLOCKED.
	out := make([]*resourcesaccess.JobAccess, 0, len(entries))
	index := make(map[string]int, len(entries))
	seenOriginal := make(map[string]map[string]bool)
	for _, entry := range entries {
		key := subjectJobAccessKey(entry.GetJob(), entry.GetMinimumGrade())
		oldKey := original[entry]
		if i, ok := index[key]; ok {
			if seenOriginal[key][oldKey] {
				out = append(out, entry)
				continue
			}
			seenOriginal[key][oldKey] = true
			existing := out[i]
			if (existing.GetAccess() == blockedAccess) != (entry.GetAccess() == blockedAccess) {
				return nil, &JobAccessConflictError{
					Job:   entry.GetJob(),
					Grade: entry.GetMinimumGrade(),
				}
			}
			floor, hasFloor := int32(0), false
			for _, candidate := range []*resourcesaccess.JobAccess{existing, entry} {
				if candidate.GetRequired() {
					value := candidate.GetAccess()
					if candidate.HasRequiredAccess() {
						value = candidate.GetRequiredAccess()
					}
					if !hasFloor || value > floor {
						floor = value
						hasFloor = true
					}
				}
			}
			if entry.GetAccess() > existing.GetAccess() {
				existing.SetAccess(entry.GetAccess())
			}
			if hasFloor {
				existing.SetRequired(true)
				existing.SetRequiredAccess(floor)
				if existing.GetAccess() < floor {
					existing.SetAccess(floor)
				}
			}
			continue
		}
		index[key] = len(out)
		seenOriginal[key] = map[string]bool{oldKey: true}
		out = append(out, entry)
	}
	return out, nil
}

func SanitizeAccessJobs(
	js jobGetter,
	access *resourcesaccess.Access,
) (*resourcesaccess.Access, error) {
	out := CloneAccess(access)

	jobs, err := SanitizeJobAccessEntries(js, out.GetJobs())
	if err != nil {
		return nil, err
	}

	out.Jobs = jobs

	return out, nil
}

func NormalizeRequiredAccessFloors(access *resourcesaccess.Access) *resourcesaccess.Access {
	out := CloneAccess(access)
	out.Jobs = NormalizeRequiredJobAccessFloors(out.GetJobs())
	out.Users = NormalizeRequiredUserAccessFloors(out.GetUsers())
	out.Qualifications = NormalizeRequiredQualificationAccessFloors(out.GetQualifications())

	return out
}

func NormalizeRequiredJobAccessFloors(
	entries []*resourcesaccess.JobAccess,
) []*resourcesaccess.JobAccess {
	out := cloneJobAccessEntries(entries)
	ensureRequiredAccessFloor(
		out,
		requiredAccessOps[*resourcesaccess.JobAccess]{
			accessFn: func(entry *resourcesaccess.JobAccess) int32 {
				return entry.GetAccess()
			},
			setAccessFn: func(entry *resourcesaccess.JobAccess, access int32) {
				entry.SetAccess(access)
			},
			requiredFn: func(entry *resourcesaccess.JobAccess) bool {
				return entry.GetRequired()
			},
			setRequiredAccessFn: func(entry *resourcesaccess.JobAccess, access int32) {
				entry.SetRequiredAccess(access)
			},
			hasRequiredAccessFn: func(entry *resourcesaccess.JobAccess) bool {
				return entry.HasRequiredAccess()
			},
			requiredAccessFn: func(entry *resourcesaccess.JobAccess) int32 {
				return entry.GetRequiredAccess()
			},
		},
	)

	return out
}

func NormalizeRequiredUserAccessFloors(
	entries []*resourcesaccess.UserAccess,
) []*resourcesaccess.UserAccess {
	out := cloneUserAccessEntries(entries)
	ensureRequiredAccessFloor(
		out,
		requiredAccessOps[*resourcesaccess.UserAccess]{
			accessFn: func(entry *resourcesaccess.UserAccess) int32 {
				return entry.GetAccess()
			},
			setAccessFn: func(entry *resourcesaccess.UserAccess, access int32) {
				entry.SetAccess(access)
			},
			requiredFn: func(entry *resourcesaccess.UserAccess) bool {
				return entry.GetRequired()
			},
			setRequiredAccessFn: func(entry *resourcesaccess.UserAccess, access int32) {
				entry.SetRequiredAccess(access)
			},
			hasRequiredAccessFn: func(entry *resourcesaccess.UserAccess) bool {
				return entry.HasRequiredAccess()
			},
			requiredAccessFn: func(entry *resourcesaccess.UserAccess) int32 {
				return entry.GetRequiredAccess()
			},
		},
	)

	return out
}

func NormalizeRequiredQualificationAccessFloors(
	entries []*resourcesaccess.QualificationAccess,
) []*resourcesaccess.QualificationAccess {
	out := cloneQualificationAccessEntries(entries)
	ensureRequiredAccessFloor(
		out,
		requiredAccessOps[*resourcesaccess.QualificationAccess]{
			accessFn: func(entry *resourcesaccess.QualificationAccess) int32 {
				return entry.GetAccess()
			},
			setAccessFn: func(entry *resourcesaccess.QualificationAccess, access int32) {
				entry.SetAccess(access)
			},
			requiredFn: func(entry *resourcesaccess.QualificationAccess) bool {
				return entry.GetRequired()
			},
			setRequiredAccessFn: func(entry *resourcesaccess.QualificationAccess, access int32) {
				entry.SetRequiredAccess(access)
			},
			hasRequiredAccessFn: func(entry *resourcesaccess.QualificationAccess) bool {
				return entry.HasRequiredAccess()
			},
			requiredAccessFn: func(entry *resourcesaccess.QualificationAccess) int32 {
				return entry.GetRequiredAccess()
			},
		},
	)

	return out
}

func ApplyRequiredAccessOverlay(
	current *resourcesaccess.Access,
	required *resourcesaccess.Access,
	maxEntries int,
) (*resourcesaccess.Access, error) {
	out := CloneAccess(current)
	if required != nil && !required.IsEmpty() {
		out.Jobs = mergeRequiredJobAccessEntries(out.GetJobs(), required.GetJobs())
		out.Users = mergeRequiredUserAccessEntries(out.GetUsers(), required.GetUsers())
		out.Qualifications = mergeRequiredQualificationAccessEntries(
			out.GetQualifications(),
			required.GetQualifications(),
		)
	}

	out = NormalizeRequiredAccessFloors(out)

	if err := validateAccessLimit(out, maxEntries); err != nil {
		return nil, err
	}

	return out, nil
}

func EnsureMinimumAccess(
	current *resourcesaccess.Access,
	fallback *resourcesaccess.Access,
	maxEntries int,
) (*resourcesaccess.Access, error) {
	out := CloneAccess(current)
	if out.IsEmpty() && fallback != nil {
		out = CloneAccess(fallback)
	}

	out = NormalizeRequiredAccessFloors(out)

	if err := validateAccessLimit(out, maxEntries); err != nil {
		return nil, err
	}

	return out, nil
}

type accessEntryOps[T any, K comparable] struct {
	keyFn         func(T) K
	accessFn      func(T) int32
	setAccessFn   func(T, int32)
	requiredFn    func(T) bool
	setRequiredFn func(T, bool)
	cloneFn       func(T) T
}

type accessEntryFloorOps[T any, K comparable] struct {
	accessEntryOps[T, K]

	requiredAccessFn    func(T) int32
	setRequiredAccessFn func(T, int32)
	hasRequiredAccessFn func(T) bool
}

type requiredAccessOps[T any] struct {
	accessFn            func(T) int32
	setAccessFn         func(T, int32)
	requiredFn          func(T) bool
	setRequiredAccessFn func(T, int32)
	hasRequiredAccessFn func(T) bool
	requiredAccessFn    func(T) int32
}

func mergeRequiredEntriesWithFloor[T any, K comparable](
	current []T,
	required []T,
	ops accessEntryFloorOps[T, K],
) []T {
	out := cloneEntries(current, ops.cloneFn)
	if len(required) == 0 {
		return out
	}

	indexByKey := make(map[K]int, len(out))
	for i, entry := range out {
		indexByKey[ops.keyFn(entry)] = i
	}

	for _, entry := range required {
		if !ops.requiredFn(entry) {
			continue
		}

		key := ops.keyFn(entry)
		if idx, ok := indexByKey[key]; ok {
			// A required floor is derived from the entry's original access when
			// it is absent; raising current access must not raise that floor.
			floor := ops.accessFn(entry)
			if ops.hasRequiredAccessFn(entry) {
				floor = ops.requiredAccessFn(entry)
			}
			if ops.requiredFn(out[idx]) {
				currentFloor := ops.accessFn(out[idx])
				if ops.hasRequiredAccessFn(out[idx]) {
					currentFloor = ops.requiredAccessFn(out[idx])
				}
				floor = max(floor, currentFloor)
			}
			if ops.accessFn(out[idx]) < ops.accessFn(entry) {
				ops.setAccessFn(out[idx], ops.accessFn(entry))
			}
			ops.setRequiredFn(out[idx], true)
			ops.setRequiredAccessFn(out[idx], floor)
			continue
		}

		cloned := ops.cloneFn(entry)
		ops.setRequiredFn(cloned, true)
		out = append(out, cloned)
		indexByKey[key] = len(out) - 1
	}

	return out
}

func ensureRequiredAccessFloor[T any](
	entries []T,
	ops requiredAccessOps[T],
) {
	for _, entry := range entries {
		if !ops.requiredFn(entry) {
			continue
		}

		if !ops.hasRequiredAccessFn(entry) {
			ops.setRequiredAccessFn(entry, ops.accessFn(entry))
		}

		floor := ops.requiredAccessFn(entry)
		if ops.accessFn(entry) < floor {
			ops.setAccessFn(entry, floor)
		}
	}
}

func cloneEntries[T any](entries []T, cloneFn func(T) T) []T {
	if len(entries) == 0 {
		return []T{}
	}

	out := make([]T, 0, len(entries))
	for _, entry := range entries {
		out = append(out, cloneFn(entry))
	}

	return out
}

func mergeRequiredJobAccessEntries(
	current []*resourcesaccess.JobAccess,
	required []*resourcesaccess.JobAccess,
) []*resourcesaccess.JobAccess {
	out := mergeRequiredEntriesWithFloor(
		current,
		required,
		accessEntryFloorOps[*resourcesaccess.JobAccess, string]{
			keyFn: func(entry *resourcesaccess.JobAccess) string {
				return subjectJobAccessKey(entry.GetJob(), entry.GetMinimumGrade())
			},
			accessFn: func(entry *resourcesaccess.JobAccess) int32 {
				return entry.GetAccess()
			},
			setAccessFn: func(entry *resourcesaccess.JobAccess, access int32) {
				entry.SetAccess(access)
			},
			requiredFn: func(entry *resourcesaccess.JobAccess) bool {
				return entry.GetRequired()
			},
			setRequiredFn: func(entry *resourcesaccess.JobAccess, required bool) {
				entry.SetRequired(required)
			},
			cloneFn: cloneJobAccessEntry,
			requiredAccessFn: func(entry *resourcesaccess.JobAccess) int32 {
				return entry.GetRequiredAccess()
			},
			setRequiredAccessFn: func(entry *resourcesaccess.JobAccess, access int32) {
				entry.SetRequiredAccess(access)
			},
			hasRequiredAccessFn: func(entry *resourcesaccess.JobAccess) bool {
				return entry.HasRequiredAccess()
			},
		},
	)

	return out
}

func mergeRequiredUserAccessEntries(
	current []*resourcesaccess.UserAccess,
	required []*resourcesaccess.UserAccess,
) []*resourcesaccess.UserAccess {
	out := mergeRequiredEntriesWithFloor(
		current,
		required,
		accessEntryFloorOps[*resourcesaccess.UserAccess, int32]{
			keyFn: func(entry *resourcesaccess.UserAccess) int32 {
				return entry.GetUserId()
			},
			accessFn: func(entry *resourcesaccess.UserAccess) int32 {
				return entry.GetAccess()
			},
			setAccessFn: func(entry *resourcesaccess.UserAccess, access int32) {
				entry.SetAccess(access)
			},
			requiredFn: func(entry *resourcesaccess.UserAccess) bool {
				return entry.GetRequired()
			},
			setRequiredFn: func(entry *resourcesaccess.UserAccess, required bool) {
				entry.SetRequired(required)
			},
			cloneFn: cloneUserAccessEntry,
			requiredAccessFn: func(entry *resourcesaccess.UserAccess) int32 {
				return entry.GetRequiredAccess()
			},
			setRequiredAccessFn: func(entry *resourcesaccess.UserAccess, access int32) {
				entry.SetRequiredAccess(access)
			},
			hasRequiredAccessFn: func(entry *resourcesaccess.UserAccess) bool {
				return entry.HasRequiredAccess()
			},
		},
	)

	return out
}

func mergeRequiredQualificationAccessEntries(
	current []*resourcesaccess.QualificationAccess,
	required []*resourcesaccess.QualificationAccess,
) []*resourcesaccess.QualificationAccess {
	out := mergeRequiredEntriesWithFloor(
		current,
		required,
		accessEntryFloorOps[*resourcesaccess.QualificationAccess, int64]{
			keyFn: func(entry *resourcesaccess.QualificationAccess) int64 {
				return entry.GetQualificationId()
			},
			accessFn: func(entry *resourcesaccess.QualificationAccess) int32 {
				return entry.GetAccess()
			},
			setAccessFn: func(entry *resourcesaccess.QualificationAccess, access int32) {
				entry.SetAccess(access)
			},
			requiredFn: func(entry *resourcesaccess.QualificationAccess) bool {
				return entry.GetRequired()
			},
			setRequiredFn: func(entry *resourcesaccess.QualificationAccess, required bool) {
				entry.SetRequired(required)
			},
			cloneFn: cloneQualificationAccessEntry,
			requiredAccessFn: func(entry *resourcesaccess.QualificationAccess) int32 {
				return entry.GetRequiredAccess()
			},
			setRequiredAccessFn: func(entry *resourcesaccess.QualificationAccess, access int32) {
				entry.SetRequiredAccess(access)
			},
			hasRequiredAccessFn: func(entry *resourcesaccess.QualificationAccess) bool {
				return entry.HasRequiredAccess()
			},
		},
	)

	return out
}

func cloneJobAccessEntry(in *resourcesaccess.JobAccess) *resourcesaccess.JobAccess {
	return proto.Clone(in).(*resourcesaccess.JobAccess)
}

func cloneUserAccessEntry(in *resourcesaccess.UserAccess) *resourcesaccess.UserAccess {
	return proto.Clone(in).(*resourcesaccess.UserAccess)
}

func cloneQualificationAccessEntry(
	in *resourcesaccess.QualificationAccess,
) *resourcesaccess.QualificationAccess {
	return proto.Clone(in).(*resourcesaccess.QualificationAccess)
}

func cloneJobAccessEntries(entries []*resourcesaccess.JobAccess) []*resourcesaccess.JobAccess {
	return cloneEntries(entries, cloneJobAccessEntry)
}

func cloneUserAccessEntries(entries []*resourcesaccess.UserAccess) []*resourcesaccess.UserAccess {
	return cloneEntries(entries, cloneUserAccessEntry)
}

func cloneQualificationAccessEntries(
	entries []*resourcesaccess.QualificationAccess,
) []*resourcesaccess.QualificationAccess {
	return cloneEntries(entries, cloneQualificationAccessEntry)
}

func validateAccessLimit(access *resourcesaccess.Access, maxEntries int) error {
	if access == nil || maxEntries <= 0 {
		return nil
	}

	if len(access.GetJobs()) > maxEntries {
		return &AccessEntryLimitError{Kind: "jobs", Max: maxEntries, Actual: len(access.GetJobs())}
	}
	if len(access.GetUsers()) > maxEntries {
		return &AccessEntryLimitError{
			Kind:   "users",
			Max:    maxEntries,
			Actual: len(access.GetUsers()),
		}
	}
	if len(access.GetQualifications()) > maxEntries {
		return &AccessEntryLimitError{
			Kind:   "qualifications",
			Max:    maxEntries,
			Actual: len(access.GetQualifications()),
		}
	}

	return nil
}
