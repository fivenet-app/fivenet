package calendar

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	pbcalendar "github.com/fivenet-app/fivenet/v2026/gen/go/proto/services/calendar"
	"github.com/fivenet-app/fivenet/v2026/pkg/grpc/auth"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var defaultPersonalReminderTimes = []int32{0, 900}

func normalizePersonalReminderTimes(times []int32) ([]int32, error) {
	allowed := []int32{0, 60, 300, 600, 900, 1800}
	out := make([]int32, 0, len(times))
	for _, value := range times {
		if !slices.Contains(allowed, value) {
			return nil, fmt.Errorf("unsupported reminder offset %d", value)
		}
		if !slices.Contains(out, value) {
			out = append(out, value)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (s *Server) getPersonalReminderSettings(
	ctx context.Context,
	userID int32,
) ([]int32, bool, error) {
	t := table.FivenetUserCalendarReminderSettings
	var rows []struct {
		ReminderTimes string `alias:"reminder_times"`
	}
	err := t.SELECT(t.ReminderTimes.AS("reminder_times")).
		WHERE(t.UserID.EQ(mysql.Int32(userID))).
		QueryContext(ctx, s.db, &rows)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, qrm.ErrNoRows) ||
		(err == nil && len(rows) == 0) {
		return slices.Clone(defaultPersonalReminderTimes), false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var offsets []int32
	if err := json.Unmarshal([]byte(rows[0].ReminderTimes), &offsets); err != nil {
		return nil, false, err
	}
	offsets, err = normalizePersonalReminderTimes(offsets)
	return offsets, true, err
}

func (s *Server) GetCalendarReminderSettings(
	ctx context.Context,
	_ *pbcalendar.GetCalendarReminderSettingsRequest,
) (*pbcalendar.GetCalendarReminderSettingsResponse, error) {
	user := auth.MustGetUserInfoFromContext(ctx)
	offsets, initialized, err := s.getPersonalReminderSettings(ctx, user.GetUserId())
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to retrieve calendar reminder settings")
	}
	return &pbcalendar.GetCalendarReminderSettingsResponse{
		ReminderTimes: offsets,
		Initialized:   initialized,
	}, nil
}

func (s *Server) SetCalendarReminderSettings(
	ctx context.Context,
	req *pbcalendar.SetCalendarReminderSettingsRequest,
) (*pbcalendar.SetCalendarReminderSettingsResponse, error) {
	user := auth.MustGetUserInfoFromContext(ctx)
	offsets, err := normalizePersonalReminderTimes(req.GetReminderTimes())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	raw, err := json.Marshal(offsets)
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to encode calendar reminder settings")
	}
	t := table.FivenetUserCalendarReminderSettings
	stmt := t.INSERT(t.UserID, t.ReminderTimes).VALUES(user.GetUserId(), string(raw))
	if req.GetInitializeOnly() {
		stmt = stmt.ON_DUPLICATE_KEY_UPDATE(t.UserID.SET(t.UserID))
	} else {
		stmt = stmt.ON_DUPLICATE_KEY_UPDATE(t.ReminderTimes.SET(mysql.String(string(raw))))
	}
	if _, err := stmt.ExecContext(ctx, s.db); err != nil {
		return nil, status.Error(codes.Internal, "failed to save calendar reminder settings")
	}
	stored, _, err := s.getPersonalReminderSettings(ctx, user.GetUserId())
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to retrieve calendar reminder settings")
	}
	return &pbcalendar.SetCalendarReminderSettingsResponse{ReminderTimes: stored}, nil
}
