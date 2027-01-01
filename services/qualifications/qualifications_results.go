package qualifications

import (
	"context"
	"fmt"
	"strings"

	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/audit"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/common"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/notifications"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/qualifications"
	qualificationsaccess "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/qualifications/access"
	qualificationsactivity "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/qualifications/activity"
	qualificationsexam "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/qualifications/exam"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/userinfo"
	usershort "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/users/short"
	pbqualifications "github.com/fivenet-app/fivenet/v2026/gen/go/proto/services/qualifications"
	"github.com/fivenet-app/fivenet/v2026/pkg/dbutils"
	"github.com/fivenet-app/fivenet/v2026/pkg/grpc/auth"
	"github.com/fivenet-app/fivenet/v2026/pkg/grpc/errswrap"
	grpc_audit "github.com/fivenet-app/fivenet/v2026/pkg/grpc/interceptors/audit"
	"github.com/fivenet-app/fivenet/v2026/pkg/notifi"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	errorsqualifications "github.com/fivenet-app/fivenet/v2026/services/qualifications/errors"
	citizenshydrator "github.com/fivenet-app/fivenet/v2026/stores/citizens/hydrator"
	qualificationsstore "github.com/fivenet-app/fivenet/v2026/stores/qualifications"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
	logging "github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/logging"
)

var tJobLabels = table.FivenetJobLabels

func (s *Server) ListQualificationsResults(
	ctx context.Context,
	req *pbqualifications.ListQualificationsResultsRequest,
) (*pbqualifications.ListQualificationsResultsResponse, error) {
	if req.GetQualificationId() > 0 {
		logging.InjectFields(
			ctx,
			logging.Fields{qualificationIDLogFieldKey, req.GetQualificationId()},
		)
	}

	userInfo := auth.MustGetUserInfoFromContext(ctx)

	if req.GetQualificationId() > 0 {
		check, err := s.access.CanUserAccessTarget(
			ctx,
			req.GetQualificationId(),
			userInfo,
			int32(qualificationsaccess.AccessLevel_ACCESS_LEVEL_GRADE),
		)
		if err != nil {
			return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
		}
		if !check {
			return nil, errorsqualifications.ErrFailedQuery
		}
	}

	resp, err := s.store.ListQualificationsResults(
		ctx,
		qualificationsstore.ListQualificationsResultsOptions{
			Pagination:      req.GetPagination(),
			Sort:            req.GetSort(),
			QualificationID: req.GetQualificationId(),
			Status:          req.GetStatus(),
			UserIDs:         req.GetUserIds(),
			Search:          req.GetSearch(),
		},
		userInfo,
	)
	if err != nil {
		return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
	}

	targets := make([]citizenshydrator.BasicTarget, 0, len(resp.GetResults())*2)
	for i, result := range resp.GetResults() {
		if result.GetUserId() > 0 {
			targets = append(targets, citizenshydrator.BasicTarget{
				UserID: result.GetUserId(),
				Set: func(user *usershort.UserShort) {
					resp.Results[i].User = user
				},
			})
		}
		if result.GetCreatorId() > 0 {
			targets = append(targets, citizenshydrator.BasicTarget{
				UserID: result.GetCreatorId(),
				Set: func(user *usershort.UserShort) {
					resp.Results[i].Creator = user
				},
			})
		}
	}
	if len(targets) > 0 {
		hydrateShort := s.hydrator.HydrateBasicTargetsSafeFunc(userInfo)
		if err := hydrateShort(ctx, nil, targets); err != nil {
			return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
		}
	}

	return resp, nil
}

func (s *Server) CreateOrUpdateQualificationResult(
	ctx context.Context,
	req *pbqualifications.CreateOrUpdateQualificationResultRequest,
) (*pbqualifications.CreateOrUpdateQualificationResultResponse, error) {
	logging.InjectFields(
		ctx,
		logging.Fields{
			qualificationIDLogFieldKey, req.GetResult().GetQualificationId(),
			qualificationIDLogFieldKey, req.GetResult().GetUserId(),
		},
	)
	userInfo := auth.MustGetUserInfoFromContext(ctx)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
	}
	defer tx.Rollback()
	publishNotifications := make([]func(context.Context) error, 0, 1)

	check, err := s.access.CanUserAccessTarget(
		ctx,
		req.GetResult().GetQualificationId(),
		userInfo,
		int32(qualificationsaccess.AccessLevel_ACCESS_LEVEL_GRADE),
	)
	if err != nil {
		return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
	}
	if !check {
		return nil, errorsqualifications.ErrFailedQuery
	}

	resultId, err := s.createOrUpdateQualificationResult(
		ctx,
		tx,
		req.GetResult().GetQualificationId(),
		req.GetResult().GetId(),
		userInfo,
		req.GetResult().GetUserId(),
		req.GetResult().GetStatus(),
		//nolint:protogetter // The value is needed as a pointer
		req.GetResult().Score,
		req.GetResult().GetSummary(),
		false,
		req.GetGrading(),
		req.GetSkipNotification(),
		&publishNotifications,
	)
	if err != nil {
		return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
	}
	if err := tx.Commit(); err != nil {
		return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
	}
	s.sendQualificationObjectEvent(ctx, req.GetResult().GetQualificationId(), userInfo.GetUserId())
	notifi.PublishAfterCommit(
		ctx,
		s.logger,
		"qualification_result_updated",
		publishNotifications...)

	result, err := s.getQualificationResult(
		ctx,
		req.GetResult().GetQualificationId(),
		resultId,
		nil,
		userInfo,
		req.GetResult().GetUserId(),
		false,
	)
	if err != nil {
		return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
	}

	return &pbqualifications.CreateOrUpdateQualificationResultResponse{
		Result: result,
	}, nil
}

func (s *Server) createOrUpdateQualificationResult(
	ctx context.Context,
	tx qrm.DB,
	qualificationId int64,
	resultId int64,
	userInfo *userinfo.UserInfo,
	userId int32,
	status qualifications.ResultStatus,
	score *float32,
	summary string,
	autoGraded bool,
	grading *qualificationsexam.ExamGrading,
	skipNotification bool,
	publishNotifications *[]func(context.Context) error,
) (int64, error) {
	previousResult, err := s.getQualificationResult(
		ctx,
		qualificationId,
		resultId,
		nil,
		userInfo,
		userId,
		false,
	)
	if err != nil {
		return 0, err
	}
	currentResult, err := s.getQualificationResult(
		ctx,
		qualificationId,
		resultId,
		[]qualifications.ResultStatus{qualifications.ResultStatus_RESULT_STATUS_SUCCESSFUL},
		userInfo,
		userId,
		false,
	)
	if err != nil {
		return 0, err
	}

	quali, err := s.store.GetQualification(
		ctx,
		qualificationId,
		userInfo,
		false,
	)
	if err != nil {
		return 0, err
	}
	var examAttemptID *string
	if resultId <= 0 &&
		quali.GetExamMode() > qualificationsexam.QualificationExamMode_QUALIFICATION_EXAM_MODE_DISABLED &&
		grading != nil {
		examUser, err := s.store.GetExamUser(ctx, tx, quali.GetId(), userId)
		if err != nil {
			return 0, err
		}
		if examUser != nil && examUser.GetAttemptId() != "" {
			attemptID := examUser.GetAttemptId()
			examAttemptID = &attemptID
		}
	}

	// There is currently no result with status successful
	if resultId <= 0 &&
		(currentResult == nil || (currentResult.GetStatus() != qualifications.ResultStatus_RESULT_STATUS_SUCCESSFUL && status != qualifications.ResultStatus_RESULT_STATUS_SUCCESSFUL)) {
		lastId, err := s.store.CreateQualificationResult(
			ctx,
			tx,
			quali.GetId(),
			userId,
			status,
			score,
			summary,
			autoGraded,
			examAttemptID,
			userInfo,
		)
		if err != nil {
			return 0, err
		}
		resultId = lastId
	} else {
		result, err := s.getQualificationResult(
			ctx,
			quali.GetId(),
			resultId,
			nil,
			userInfo,
			userId,
			false,
		)
		if err != nil {
			return 0, err
		}
		if result == nil {
			return 0, qrm.ErrNoRows
		}

		userId = result.GetUserId()
		if err := s.store.UpdateQualificationResult(
			ctx,
			tx,
			quali.GetId(),
			resultId,
			userId,
			status,
			score,
			summary,
		); err != nil {
			return 0, err
		}
	}

	if quali.GetExamMode() > qualificationsexam.QualificationExamMode_QUALIFICATION_EXAM_MODE_DISABLED &&
		grading != nil {
		examUser, err := s.store.GetExamUser(ctx, tx, quali.GetId(), userId)
		if err != nil {
			return 0, err
		}
		if err := s.store.UpdateExamResponseGrading(
			ctx,
			tx,
			examUser.GetAttemptId(),
			grading,
		); err != nil {
			return 0, err
		}
	}

	if err := s.syncQualificationResultLabel(
		ctx,
		tx,
		userInfo,
		quali,
		userId,
		status == qualifications.ResultStatus_RESULT_STATUS_SUCCESSFUL,
	); err != nil {
		return 0, err
	}

	// If the result is successful, complete the request status
	if status == qualifications.ResultStatus_RESULT_STATUS_SUCCESSFUL {
		if err := s.store.UpdateRequestStatus(
			ctx,
			tx,
			qualificationId,
			userId,
			qualifications.RequestStatus_REQUEST_STATUS_COMPLETED,
		); err != nil {
			return 0, err
		}
	} else {
		// Keep the failed attempt and responses available to tutors until the
		// regular retention cleanup. Only the request is soft-deleted here;
		// starting a later retake removes the old attempt atomically.
		if err := s.softDeleteQualificationRequest(ctx, tx, qualificationId, userId); err != nil {
			return 0, err
		}
	}
	activityType := qualificationsactivity.QualificationActivityType_QUALIFICATION_ACTIVITY_TYPE_RESULT_UPDATED
	if previousResult == nil {
		activityType = qualificationsactivity.QualificationActivityType_QUALIFICATION_ACTIVITY_TYPE_RESULT_CREATED
	}
	if err := s.addQualificationActivity(
		ctx,
		tx,
		qualificationId,
		activityType,
		userInfo.GetUserId(),
		userId,
		&qualificationsactivity.QualificationActivityData{ResultStatus: &status, Score: score},
	); err != nil {
		return 0, err
	}

	// Only send notification when the original result had no score and wasn't in pending status
	if status != qualifications.ResultStatus_RESULT_STATUS_PENDING &&
		(previousResult == nil || previousResult.GetStatus() != status) &&
		!skipNotification &&
		userId != userInfo.GetUserId() {
		resultEntityID := resultId
		actorID := userInfo.GetUserId()
		entityType := "qualifications.result"
		notificationData, err := s.qualificationNotificationData(ctx, userId, qualificationId)
		if err != nil {
			return 0, err
		}
		publish, err := s.notif.PrepareUserNotification(
			ctx,
			tx,
			notifi.NewUserNotification(notifi.UserNotificationParams{
				UserID: userId,
				Title: &common.I18NItem{
					Key: "notifications.qualifications.result_updated.title",
				},
				Content: &common.I18NItem{
					Key: "notifications.qualifications.result_updated.content",
					Parameters: map[string]string{
						"abbreviation": quali.GetAbbreviation(),
						"title":        quali.GetTitle(),
					},
				},
				Category:    notifications.NotificationCategory_NOTIFICATION_CATEGORY_QUALIFICATIONS,
				Kind:        notifications.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_RESULT_UPDATED,
				Type:        notifications.NotificationType_NOTIFICATION_TYPE_INFO,
				ActorUserID: &actorID,
				EntityType:  &entityType,
				EntityID:    &resultEntityID,
				Data:        notificationData,
			}),
		)
		if err != nil {
			return 0, err
		}
		if publish != nil {
			*publishNotifications = append(*publishNotifications, publish)
		}
	}

	return resultId, nil
}

func (s *Server) getQualificationResult(
	ctx context.Context,
	qualificationId int64,
	resultId int64,
	status []qualifications.ResultStatus,
	userInfo *userinfo.UserInfo,
	userId int32,
	includeDeleted bool,
) (*qualifications.QualificationResult, error) {
	result, err := s.store.GetQualificationResult(
		ctx,
		qualificationId,
		resultId,
		status,
		userInfo,
		userId,
		includeDeleted,
	)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, nil
	}

	targets := make([]citizenshydrator.BasicTarget, 0, 2)
	if result.GetUserId() > 0 {
		targets = append(targets, citizenshydrator.BasicTarget{
			UserID: result.GetUserId(),
			Set: func(user *usershort.UserShort) {
				result.User = user
			},
		})
	}
	if result.GetCreatorId() > 0 {
		targets = append(targets, citizenshydrator.BasicTarget{
			UserID: result.GetCreatorId(),
			Set: func(user *usershort.UserShort) {
				result.Creator = user
			},
		})
	}
	if len(targets) > 0 {
		hydrateShort := s.hydrator.HydrateBasicTargetsSafeFunc(userInfo)
		if err := hydrateShort(ctx, nil, targets); err != nil {
			return nil, err
		}
	}

	if !userInfo.GetJobAdmin() && result.GetDeletedAt() != nil {
		return nil, errorsqualifications.ErrQualiViewDenied
	}

	return result, nil
}

func (s *Server) DeleteQualificationResult(
	ctx context.Context,
	req *pbqualifications.DeleteQualificationResultRequest,
) (*pbqualifications.DeleteQualificationResultResponse, error) {
	userInfo := auth.MustGetUserInfoFromContext(ctx)

	result, err := s.getQualificationResult(
		ctx,
		0,
		req.GetResultId(),
		nil,
		userInfo,
		0,
		userInfo.GetJobAdmin(),
	)
	if err != nil {
		return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
	}
	if result == nil {
		return &pbqualifications.DeleteQualificationResultResponse{}, nil
	}

	check, err := s.access.CanUserAccessTarget(
		ctx,
		result.GetQualificationId(),
		userInfo,
		int32(qualificationsaccess.AccessLevel_ACCESS_LEVEL_EDIT),
	)
	if err != nil {
		return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
	}
	if !check {
		return nil, errorsqualifications.ErrFailedQuery
	}

	quali, err := s.store.GetQualification(
		ctx,
		result.GetQualificationId(),
		userInfo,
		false,
	)
	if err != nil {
		return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
	}

	// Begin transaction
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
	}
	// Defer a rollback in case anything fails
	defer tx.Rollback()
	if result.GetDeletedAt() != nil && userInfo.GetJobAdmin() {
		if err := s.store.RestoreQualificationResult(
			ctx,
			tx,
			result.GetId(),
			result.GetQualificationId(),
		); err != nil {
			return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
		}
		if err := s.addQualificationActivity(
			ctx,
			tx,
			result.GetQualificationId(),
			qualificationsactivity.QualificationActivityType_QUALIFICATION_ACTIVITY_TYPE_RESULT_RESTORED,
			userInfo.GetUserId(),
			result.GetUserId(),
			nil,
		); err != nil {
			return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
		}
		if result.GetStatus() == qualifications.ResultStatus_RESULT_STATUS_SUCCESSFUL {
			if result.GetExamAttemptId() != "" {
				if err := s.store.RestoreQualificationRequest(
					ctx,
					tx,
					result.GetQualificationId(),
					result.GetUserId(),
					qualifications.RequestStatus_REQUEST_STATUS_COMPLETED,
					result.GetExamAttemptId(),
				); err != nil {
					return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
				}
			}
			if err := s.syncQualificationResultLabel(
				ctx,
				tx,
				userInfo,
				quali,
				result.GetUserId(),
				true,
			); err != nil {
				return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
			}
		}
		if err := tx.Commit(); err != nil {
			return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
		}
		s.sendQualificationObjectEvent(ctx, result.GetQualificationId(), userInfo.GetUserId())

		grpc_audit.SetAction(ctx, audit.EventAction_EVENT_ACTION_RESTORED)
		return &pbqualifications.DeleteQualificationResultResponse{}, nil
	}
	if err := s.store.DeleteQualificationResult(ctx, tx, result.GetId()); err != nil {
		return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
	}
	if attemptID := result.GetExamAttemptId(); attemptID != "" {
		// Keep the ended exam-user row as a short-lived attempt tombstone so a
		// deleted result can still restore its matching request. Responses are
		// removed immediately; the housekeeper removes the attempt row later.
		if err := s.deleteQualificationResultAttempt(ctx, tx, result); err != nil {
			return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
		}
	}
	if err := s.addQualificationActivity(
		ctx,
		tx,
		result.GetQualificationId(),
		qualificationsactivity.QualificationActivityType_QUALIFICATION_ACTIVITY_TYPE_RESULT_DELETED,
		userInfo.GetUserId(),
		result.GetUserId(),
		nil,
	); err != nil {
		return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
	}
	if result.GetStatus() == qualifications.ResultStatus_RESULT_STATUS_SUCCESSFUL {
		if err := s.syncQualificationResultLabel(
			ctx,
			tx,
			userInfo,
			quali,
			result.GetUserId(),
			false,
		); err != nil {
			return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
		}
	}

	var publishNotification func(context.Context) error
	if !req.GetSkipNotification() && result.GetUserId() != userInfo.GetUserId() {
		resultID := result.GetId()
		actorID := userInfo.GetUserId()
		entityType := "qualifications.result"
		notificationData, err := s.qualificationNotificationData(
			ctx,
			result.GetUserId(),
			result.GetQualificationId(),
		)
		if err != nil {
			return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
		}
		publishNotification, err = s.notif.PrepareUserNotification(
			ctx,
			tx,
			notifi.NewUserNotification(notifi.UserNotificationParams{
				UserID: result.GetUserId(),
				Title:  &common.I18NItem{Key: "notifications.qualifications.result_deleted.title"},
				Content: &common.I18NItem{
					Key: "notifications.qualifications.result_deleted.content",
				},
				Category:    notifications.NotificationCategory_NOTIFICATION_CATEGORY_QUALIFICATIONS,
				Kind:        notifications.NotificationKind_NOTIFICATION_KIND_QUALIFICATION_RESULT_DELETED,
				Type:        notifications.NotificationType_NOTIFICATION_TYPE_WARNING,
				ActorUserID: &actorID,
				EntityType:  &entityType,
				EntityID:    &resultID,
				Data:        notificationData,
			}),
		)
		if err != nil {
			return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
		}
	}

	// Commit the transaction
	if err := tx.Commit(); err != nil {
		return nil, errswrap.NewError(err, errorsqualifications.ErrFailedQuery)
	}
	s.sendQualificationObjectEvent(ctx, result.GetQualificationId(), userInfo.GetUserId())

	notifi.PublishAfterCommit(ctx, s.logger, "qualification_result_deleted", publishNotification)

	grpc_audit.SetAction(ctx, audit.EventAction_EVENT_ACTION_DELETED)

	return &pbqualifications.DeleteQualificationResultResponse{}, nil
}

func (s *Server) deleteQualificationResultAttempt(
	ctx context.Context,
	tx qrm.DB,
	result *qualifications.QualificationResult,
) error {
	attemptID := result.GetExamAttemptId()
	if attemptID == "" {
		return nil
	}
	if err := s.store.DeleteQualificationRequestByAttemptID(ctx, tx, attemptID); err != nil {
		return err
	}
	return s.store.DeleteExamResponses(ctx, tx, attemptID)
}

// syncQualificationResultLabel keeps the externally visible label in step with
// the result success map, which store mutations maintain atomically.
func (s *Server) syncQualificationResultLabel(
	ctx context.Context,
	tx qrm.DB,
	userInfo *userinfo.UserInfo,
	quali *qualifications.Qualification,
	userId int32,
	hasSuccessfulResult bool,
) error {
	if !quali.GetLabelSyncEnabled() {
		return nil
	}

	return s.handleColleagueLabelSync(ctx, tx, userInfo, quali, userId, hasSuccessfulResult)
}

func (s *Server) handleColleagueLabelSync(
	ctx context.Context,
	tx qrm.DB,
	userInfo *userinfo.UserInfo,
	quali *qualifications.Qualification,
	targetUserId int32,
	addLabel bool,
) error {
	if quali.LabelSyncFormat == nil || quali.GetLabelSyncFormat() == "" {
		defaultFormat := QualificationsLabelDefaultFormat
		quali.LabelSyncFormat = &defaultFormat
	}

	labelName := strings.ReplaceAll(quali.GetLabelSyncFormat(), "%abbr%", quali.GetAbbreviation())
	labelName = strings.ReplaceAll(labelName, "%name%", quali.GetTitle())
	labelName = strings.TrimSpace(labelName)

	// Make sure that the label isn't empty when all is screwed up
	if labelName == "" {
		labelName = fmt.Sprintf("%s: %s", quali.GetAbbreviation(), quali.GetTitle())
	}

	// Create label if it doesn't exist yet
	createStmt := tJobLabels.
		INSERT(
			tJobLabels.Job,
			tJobLabels.Name,
			tJobLabels.Color,
		).
		VALUES(
			userInfo.GetJob(),
			labelName,
			"#5c7aff", // Default color if not set
		)

	var labelId int64
	res, err := createStmt.ExecContext(ctx, tx)
	if err != nil {
		if !dbutils.IsDuplicateError(err) {
			return err
		}

		// Retrieve existing label
		tJobLabels := tJobLabels.AS("label")

		stmt := tJobLabels.
			SELECT(
				tJobLabels.ID.AS("id"),
			).
			FROM(tJobLabels).
			WHERE(mysql.AND(
				tJobLabels.Job.EQ(mysql.String(userInfo.GetJob())),
				tJobLabels.Name.EQ(mysql.String(labelName)),
			)).
			LIMIT(1)

		dest := struct {
			ID int64 `alias:"id"`
		}{}
		if err := stmt.QueryContext(ctx, tx, &dest); err != nil {
			return err
		}

		labelId = dest.ID
	} else {
		lastId, err := res.LastInsertId()
		if err != nil {
			return err
		}

		labelId = lastId
	}

	tUserLabels := table.FivenetJobColleagueLabels

	// Ensure that the colleague has the label set if successful result or removed
	if addLabel {
		stmt := tUserLabels.
			INSERT(
				tUserLabels.UserID,
				tUserLabels.Job,
				tUserLabels.LabelID,
			).
			VALUES(
				targetUserId,
				userInfo.GetJob(),
				labelId,
			)

		if _, err := stmt.ExecContext(ctx, tx); err != nil {
			if !dbutils.IsDuplicateError(err) {
				return err
			}
		}
	} else {
		stmt := tUserLabels.
			DELETE().
			WHERE(mysql.AND(
				tUserLabels.UserID.EQ(mysql.Int32(targetUserId)),
				tUserLabels.Job.EQ(mysql.String(userInfo.GetJob())),
				tUserLabels.LabelID.EQ(mysql.Int64(labelId)),
			)).
			LIMIT(1)

		if _, err := stmt.ExecContext(ctx, tx); err != nil {
			return err
		}
	}

	return nil
}
