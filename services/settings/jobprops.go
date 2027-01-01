package settings

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/audit"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/file"
	jobsprops "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/jobs/props"
	notificationsevents "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/notifications/events"
	pbsettings "github.com/fivenet-app/fivenet/v2026/gen/go/proto/services/settings"
	"github.com/fivenet-app/fivenet/v2026/pkg/filestore"
	"github.com/fivenet-app/fivenet/v2026/pkg/grpc/auth"
	"github.com/fivenet-app/fivenet/v2026/pkg/grpc/errswrap"
	grpc_audit "github.com/fivenet-app/fivenet/v2026/pkg/grpc/interceptors/audit"
	"github.com/fivenet-app/fivenet/v2026/pkg/notifi"
	errorssettings "github.com/fivenet-app/fivenet/v2026/services/settings/errors"
	grpc "google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

func (s *Server) GetJobProps(
	ctx context.Context,
	req *pbsettings.GetJobPropsRequest,
) (*pbsettings.GetJobPropsResponse, error) {
	userInfo := auth.MustGetUserInfoFromContext(ctx)

	jobProps, err := s.getJobProps(ctx, userInfo.GetJob())
	if err != nil {
		return nil, errswrap.NewError(err, errorssettings.ErrInvalidRequest)
	}

	return &pbsettings.GetJobPropsResponse{
		JobProps: jobProps,
	}, nil
}

func (s *Server) getJobProps(ctx context.Context, job string) (*jobsprops.JobProps, error) {
	props, err := s.jobsStore.GetJobProps(ctx, s.db, job)
	if err != nil {
		return nil, err
	}

	s.enricher.EnrichJobName(props)

	return props, nil
}

func (s *Server) SetJobProps(
	ctx context.Context,
	req *pbsettings.SetJobPropsRequest,
) (*pbsettings.SetJobPropsResponse, error) {
	userInfo := auth.MustGetUserInfoFromContext(ctx)

	jobProps, err := s.getJobProps(ctx, userInfo.GetJob())
	if err != nil {
		return nil, err
	}

	// Ensure that the job is the user's job
	req.GetJobProps().SetJob(userInfo.GetJob())

	if err := s.store.SetJobProps(ctx, req.GetJobProps()); err != nil {
		return nil, errswrap.NewError(err, errorssettings.ErrFailedQuery)
	}

	grpc_audit.SetAction(ctx, audit.EventAction_EVENT_ACTION_UPDATED)

	newJobProps, err := s.getJobProps(ctx, userInfo.GetJob())
	if err != nil {
		return nil, err
	}

	if !proto.Equal(newJobProps, jobProps) {
		if _, err := s.js.PublishAsyncProto(ctx,
			fmt.Sprintf("%s.%s.%s", notifi.BaseSubject, notifi.JobTopic, userInfo.GetJob()),
			&notificationsevents.JobEvent{
				Data: &notificationsevents.JobEvent_JobProps{
					JobProps: newJobProps,
				},
			}); err != nil {
			return nil, errswrap.NewError(err, errorssettings.ErrFailedQuery)
		}
	}

	return &pbsettings.SetJobPropsResponse{
		JobProps: newJobProps,
	}, nil
}

func (s *Server) GetJobDiscordSettings(
	ctx context.Context,
	req *pbsettings.GetJobDiscordSettingsRequest,
) (*pbsettings.GetJobDiscordSettingsResponse, error) {
	if s.dc == nil {
		return nil, errorssettings.ErrDiscordNotEnabled
	}

	userInfo := auth.MustGetUserInfoFromContext(ctx)
	props, err := s.getJobProps(ctx, userInfo.GetJob())
	if err != nil {
		return nil, errswrap.NewError(err, errorssettings.ErrInvalidRequest)
	}
	return &pbsettings.GetJobDiscordSettingsResponse{
		DiscordGuildId:      props.DiscordGuildId,
		DiscordSyncSettings: props.GetDiscordSyncSettings(),
		DiscordLastSync:     props.GetDiscordLastSync(),
		DiscordSyncChanges:  props.GetDiscordSyncChanges(),
	}, nil
}

func (s *Server) SetJobDiscordSettings(
	ctx context.Context,
	req *pbsettings.SetJobDiscordSettingsRequest,
) (*pbsettings.SetJobDiscordSettingsResponse, error) {
	if s.dc == nil {
		return nil, errorssettings.ErrDiscordNotEnabled
	}

	userInfo := auth.MustGetUserInfoFromContext(ctx)
	oldProps, err := s.getJobProps(ctx, userInfo.GetJob())
	if err != nil {
		return nil, err
	}
	props := &jobsprops.JobProps{
		Job:                 userInfo.GetJob(),
		DiscordGuildId:      req.DiscordGuildId,
		DiscordSyncSettings: req.GetDiscordSyncSettings(),
	}
	if err := s.store.SetJobDiscordSettings(ctx, props); err != nil {
		return nil, errswrap.NewError(err, errorssettings.ErrFailedQuery)
	}
	grpc_audit.SetAction(ctx, audit.EventAction_EVENT_ACTION_UPDATED)
	newProps, err := s.getJobProps(ctx, userInfo.GetJob())
	if err != nil {
		return nil, err
	}
	if oldProps.GetDiscordGuildId() != newProps.GetDiscordGuildId() ||
		!proto.Equal(oldProps.GetDiscordSyncSettings(), newProps.GetDiscordSyncSettings()) {
		if _, err := s.js.PublishAsyncProto(
			ctx,
			fmt.Sprintf("%s.%s.%s", notifi.BaseSubject, notifi.JobTopic, userInfo.GetJob()),
			&notificationsevents.JobEvent{
				Data: &notificationsevents.JobEvent_JobProps{JobProps: newProps},
			},
		); err != nil {
			return nil, errswrap.NewError(err, errorssettings.ErrFailedQuery)
		}
	}
	return &pbsettings.SetJobDiscordSettingsResponse{JobProps: newProps}, nil
}

func (s *Server) UploadJobLogo(
	srv grpc.ClientStreamingServer[file.UploadFileRequest, file.UploadFileResponse],
) error {
	ctx := srv.Context()

	userInfo := auth.MustGetUserInfoFromContext(ctx)

	props, err := s.getJobProps(ctx, userInfo.GetJob())
	if err != nil {
		return errswrap.NewError(err, errorssettings.ErrFailedQuery)
	}

	if props.LogoFileId != nil && props.GetLogoFileId() > 0 {
		if err := s.jobPropsFileHandler.Delete(
			ctx,
			userInfo.GetJob(),
			props.GetLogoFileId(),
		); err != nil {
			return errswrap.NewError(err, errorssettings.ErrFailedQuery)
		}
	}

	meta, err := s.jobPropsFileHandler.AwaitHandshake(srv)
	if err != nil {
		return errswrap.NewError(err, filestore.ErrInvalidUploadMeta)
	}

	name := filepath.Base(meta.GetOriginalName())
	ext := filepath.Ext(name)
	key := fmt.Sprintf("joblogos/%s%s", userInfo.GetJob(), ext)

	resp, err := s.jobPropsFileHandler.UploadFile(
		ctx,
		userInfo.GetJob(),
		key,
		meta.GetSize(),
		meta.GetContentType(),
		srv,
	)
	if err != nil {
		return err
	}

	if resp.GetId() != props.GetLogoFileId() {
		newJobProps, err := s.getJobProps(ctx, userInfo.GetJob())
		if err != nil {
			return errswrap.NewError(err, errorssettings.ErrFailedQuery)
		}

		if _, err := s.js.PublishAsyncProto(ctx,
			fmt.Sprintf("%s.%s.%s", notifi.BaseSubject, notifi.JobTopic, userInfo.GetJob()),
			&notificationsevents.JobEvent{
				Data: &notificationsevents.JobEvent_JobProps{
					JobProps: newJobProps,
				},
			}); err != nil {
			return errswrap.NewError(err, errorssettings.ErrFailedQuery)
		}
	}

	grpc_audit.SetAction(ctx, audit.EventAction_EVENT_ACTION_CREATED)

	return nil
}

func (s *Server) DeleteJobLogo(
	ctx context.Context,
	req *pbsettings.DeleteJobLogoRequest,
) (*pbsettings.DeleteJobLogoResponse, error) {
	userInfo := auth.MustGetUserInfoFromContext(ctx)

	props, err := s.getJobProps(ctx, userInfo.GetJob())
	if err != nil {
		return nil, errswrap.NewError(err, errorssettings.ErrFailedQuery)
	}

	if props.LogoFileId == nil || props.GetLogoFileId() == 0 {
		return &pbsettings.DeleteJobLogoResponse{}, nil
	}

	if err := s.jobPropsFileHandler.Delete(
		ctx,
		userInfo.GetJob(),
		props.GetLogoFileId(),
	); err != nil {
		return nil, errswrap.NewError(err, errorssettings.ErrFailedQuery)
	}

	newJobProps, err := s.getJobProps(ctx, userInfo.GetJob())
	if err != nil {
		return nil, errswrap.NewError(err, errorssettings.ErrFailedQuery)
	}

	if _, err := s.js.PublishAsyncProto(ctx,
		fmt.Sprintf("%s.%s.%s", notifi.BaseSubject, notifi.JobTopic, userInfo.GetJob()),
		&notificationsevents.JobEvent{
			Data: &notificationsevents.JobEvent_JobProps{
				JobProps: newJobProps,
			},
		}); err != nil {
		return nil, errswrap.NewError(err, errorssettings.ErrFailedQuery)
	}

	return &pbsettings.DeleteJobLogoResponse{}, nil
}
