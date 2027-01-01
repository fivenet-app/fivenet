package notifications

import (
	"context"
	"time"

	pbnotifications "github.com/fivenet-app/fivenet/v2026/gen/go/proto/services/notifications"
	"github.com/fivenet-app/fivenet/v2026/pkg/accountnotifications"
	"github.com/fivenet-app/fivenet/v2026/pkg/grpc/auth"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *Server) GetAccountNotificationSettings(
	ctx context.Context,
	_ *pbnotifications.GetAccountNotificationSettingsRequest,
) (*pbnotifications.GetAccountNotificationSettingsResponse, error) {
	user := auth.MustGetUserInfoFromContext(ctx)
	if user.GetAccountId() <= 0 {
		return nil, status.Error(codes.Unauthenticated, "account required")
	}
	settings, err := accountnotifications.Get(ctx, s.db, user.GetAccountId())
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to retrieve notification settings")
	}
	return &pbnotifications.GetAccountNotificationSettingsResponse{Settings: settings}, nil
}

func (s *Server) UpdateAccountNotificationSettings(
	ctx context.Context,
	req *pbnotifications.UpdateAccountNotificationSettingsRequest,
) (*pbnotifications.UpdateAccountNotificationSettingsResponse, error) {
	user := auth.MustGetUserInfoFromContext(ctx)
	if user.GetAccountId() <= 0 {
		return nil, status.Error(codes.Unauthenticated, "account required")
	}
	if req.BrowserDnd == nil {
		return nil, status.Error(codes.InvalidArgument, "browser DND setting is required")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to update notification settings")
	}
	defer tx.Rollback()
	if err = accountnotifications.SetBrowserDND(
		ctx,
		tx,
		user.GetAccountId(),
		req.GetBrowserDnd(),
	); err != nil {
		return nil, status.Error(codes.Internal, "failed to update notification settings")
	}
	settings, err := accountnotifications.Get(ctx, tx, user.GetAccountId())
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to read notification settings")
	}
	if err = tx.Commit(); err != nil {
		return nil, status.Error(codes.Internal, "failed to update notification settings")
	}
	publishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err = accountnotifications.Publish(
		publishCtx,
		s.js,
		user.GetAccountId(),
		settings,
	); err != nil {
		s.logger.Warn("failed to publish account notification settings", zap.Error(err))
	}
	return &pbnotifications.UpdateAccountNotificationSettingsResponse{Settings: settings}, nil
}
