package syncers

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	syncdata "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/sync/data"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/users"
	pbsync "github.com/fivenet-app/fivenet/v2026/gen/go/proto/services/sync"
	dbsyncconfig "github.com/fivenet-app/fivenet/v2026/pkg/dbsync/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc"
)

type deleteUsersClient struct {
	pbsync.SyncServiceClient

	err error
	req *pbsync.DeleteUsersRequest
}

type sendUsersClient struct {
	pbsync.SyncServiceClient

	req *pbsync.SendUsersRequest
}

func (c *sendUsersClient) SendUsers(
	_ context.Context,
	req *pbsync.SendUsersRequest,
	_ ...grpc.CallOption,
) (*pbsync.SendDataResponse, error) {
	c.req = req
	return &pbsync.SendDataResponse{}, nil
}

func (c *deleteUsersClient) DeleteUsers(
	_ context.Context,
	req *pbsync.DeleteUsersRequest,
	_ ...grpc.CallOption,
) (*pbsync.DeleteDataResponse, error) {
	c.req = req
	return &pbsync.DeleteDataResponse{}, c.err
}

func newSingleUserSync(
	t *testing.T,
	client pbsync.SyncServiceClient,
) (*UsersSync, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	query := "SELECT id, identifier FROM users WHERE id = ? LIMIT 1"
	syncer := &UsersSync{
		Syncer: &Syncer{
			logger: zap.NewNop(),
			db:     db,
			cli:    client,
			cfg: &dbsyncconfig.DBSyncConfig{
				Tables: dbsyncconfig.DBSyncSourceTables{
					Users: dbsyncconfig.UsersTable{
						DBSyncTable: dbsyncconfig.DBSyncTable{Query: &query},
					},
				},
			},
		},
		logger: zap.NewNop(),
	}
	return syncer, mock
}

func TestFetchUsersJobsJSON(t *testing.T) {
	for _, tc := range []struct{ name, json string }{
		{"job array", `[{"job":"police","grade":3,"is_primary":true}]`},
		{"side job object", `{"police":3}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			syncer, mock := newSingleUserSync(t, &sendUsersClient{})
			mock.ExpectQuery("SELECT jobs").WillReturnRows(sqlmock.NewRows([]string{"user.id", "user.jobs"}).AddRow(42, []byte(tc.json)))
			got, err := syncer.fetchUsers(t.Context(), "SELECT jobs")
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.Empty(t, got[0].GetJobs())
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestFetchUsersNestedJobsAndPhoneNumbers(t *testing.T) {
	syncer, mock := newSingleUserSync(t, &sendUsersClient{})
	mock.ExpectQuery("SELECT joined").WillReturnRows(sqlmock.NewRows([]string{
		"user.id", "user.identifier", "user.job", "user_job.job", "user_job.grade", "user_job.is_primary",
		"user_phone_number.phone_number", "user_phone_number.is_primary",
	}).AddRow(42, "char1:test", "police", "police", 3, true, "111", true).
		AddRow(42, "char1:test", "police", "ambulance", 2, false, "111", true).
		AddRow(43, "char2:test", "taxi", "taxi", 1, true, "222", true))
	got, err := syncer.fetchUsers(t.Context(), "SELECT joined")
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "police", got[0].GetJob())
	require.Len(t, got[0].GetJobs(), 2)
	assert.Equal(t, "police", got[0].GetJobs()[0].GetJob())
	assert.EqualValues(t, 3, got[0].GetJobs()[0].GetGrade())
	assert.True(t, got[0].GetJobs()[0].GetIsPrimary())
	assert.Equal(t, "ambulance", got[0].GetJobs()[1].GetJob())
	assert.False(t, got[0].GetJobs()[1].GetIsPrimary())
	require.Len(t, got[0].GetPhoneNumbers(), 1)
	assert.Equal(t, "111", got[0].GetPhoneNumbers()[0].GetNumber())
	assert.True(t, got[0].GetPhoneNumbers()[0].GetIsPrimary())
	require.Len(t, got[1].GetJobs(), 1)
	assert.Equal(t, "taxi", got[1].GetJobs()[0].GetJob())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSyncUserDeletesDestinationWhenSourceUserIsMissing(t *testing.T) {
	t.Parallel()

	client := &deleteUsersClient{}
	syncer, mock := newSingleUserSync(t, client)
	mock.ExpectQuery("SELECT id, identifier FROM users WHERE id = \\? LIMIT 1").
		WithArgs(int32(42)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "identifier"}))

	require.NoError(t, syncer.SyncUser(t.Context(), 42))
	require.NotNil(t, client.req)
	require.Equal(t, []int32{42}, client.req.GetUserIds())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSyncUserRejectsInvalidUserID(t *testing.T) {
	t.Parallel()

	syncer, mock := newSingleUserSync(t, &deleteUsersClient{})
	for _, userID := range []int32{0, -1} {
		require.Error(t, syncer.SyncUser(t.Context(), userID))
	}
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSyncUserReturnsDeleteError(t *testing.T) {
	t.Parallel()

	deleteErr := errors.New("delete unavailable")
	client := &deleteUsersClient{err: deleteErr}
	syncer, mock := newSingleUserSync(t, client)
	mock.ExpectQuery("SELECT id, identifier FROM users WHERE id = \\? LIMIT 1").
		WithArgs(int32(42)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "identifier"}))

	err := syncer.SyncUser(t.Context(), 42)
	require.Error(t, err)
	require.ErrorIs(t, err, deleteErr)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSyncUserDryRunDoesNotCallDeleteRPC(t *testing.T) {
	t.Parallel()

	client := &deleteUsersClient{}
	syncer, mock := newSingleUserSync(t, client)
	syncer.cfg.Destination.DryRun = true
	mock.ExpectQuery("SELECT id, identifier FROM users WHERE id = \\? LIMIT 1").
		WithArgs(int32(42)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "identifier"}))

	require.NoError(t, syncer.SyncUser(t.Context(), 42))
	require.Nil(t, client.req)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSendUsersDataInChunksPreservesForce(t *testing.T) {
	t.Parallel()

	client := &sendUsersClient{}
	syncer := &UsersSync{
		Syncer: &Syncer{
			logger: zap.NewNop(),
			cfg:    &dbsyncconfig.DBSyncConfig{},
			cli:    client,
		},
	}

	err := syncer.sendUsersDataInChunks(t.Context(), []*syncdata.DataUser{{UserId: 42}}, nil, true)
	require.NoError(t, err)
	require.NotNil(t, client.req)
	require.True(t, client.req.GetForce())
}

func TestCleanupUserJobUsesJobsWhenScalarJobEmpty(t *testing.T) {
	t.Parallel()

	syncer := &UsersSync{}
	user := &syncdata.DataUser{
		UserId:   11,
		Job:      "",
		JobGrade: 0,
		Jobs: []*users.UserJob{
			{Job: "", Grade: 0, IsPrimary: false},
			{Job: "ems", Grade: 1, IsPrimary: true},
			{Job: "police", Grade: 3, IsPrimary: false},
		},
	}

	syncer.cleanupUserJob(user)

	assert.Equal(t, "ems", user.GetJob())
	assert.Equal(t, int32(1), user.GetJobGrade())
	require.Len(t, user.GetJobs(), 2)
	assert.Equal(t, "ems", user.GetJobs()[0].GetJob())
	assert.True(t, user.GetJobs()[0].GetIsPrimary())
	assert.Equal(t, "police", user.GetJobs()[1].GetJob())
	assert.False(t, user.GetJobs()[1].GetIsPrimary())
}

func TestApplyFiltersAndTransformationsSkipsInvalidIdentity(t *testing.T) {
	t.Parallel()

	syncer := &UsersSync{
		Syncer: &Syncer{
			logger: zap.NewNop(),
			cfg:    &dbsyncconfig.DBSyncConfig{},
		},
		logger: zap.NewNop(),
	}
	users := []*syncdata.DataUser{
		nil,
		{Identifier: "license:zero"},
		{UserId: -1, Identifier: "license:negative"},
		{UserId: 43},
		{UserId: 44, Identifier: " \t"},
		{UserId: 42, Identifier: "license:valid"},
	}

	filtered := syncer.applyFiltersAndTransformations(users, dbsyncconfig.UsersTable{})
	require.Len(t, filtered, 1)
	require.Equal(t, int32(42), filtered[0].GetUserId())
	require.Equal(t, "license:valid", filtered[0].GetIdentifier())
}

func TestCleanupUserPhoneNumbersSetsUserIDOnFallback(t *testing.T) {
	t.Parallel()

	syncer := &UsersSync{}
	user := &syncdata.DataUser{
		UserId:      11,
		PhoneNumber: new("555-0100"),
	}

	syncer.cleanupUserPhoneNumbers(user)

	require.Len(t, user.GetPhoneNumbers(), 1)
	assert.Equal(t, int32(11), user.GetPhoneNumbers()[0].GetUserId())
}

func TestCleanupUserPhoneNumbersSetsUserIDOnAllNumbers(t *testing.T) {
	t.Parallel()

	syncer := &UsersSync{}
	user := &syncdata.DataUser{
		UserId: 11,
		PhoneNumbers: []*users.PhoneNumber{
			{UserId: 99, Number: "555-0100", IsPrimary: true},
			{Number: "555-0101"},
		},
	}

	syncer.cleanupUserPhoneNumbers(user)

	require.Len(t, user.GetPhoneNumbers(), 2)
	for _, phoneNumber := range user.GetPhoneNumbers() {
		assert.Equal(t, int32(11), phoneNumber.GetUserId())
	}
}
