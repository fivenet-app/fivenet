package documents

import (
	"context"
	"fmt"

	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/common"
	documentsaccess "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/documents/access"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/notifications"
	"github.com/fivenet-app/fivenet/v2026/pkg/notifi"
	"go.uber.org/zap"
)

// newlyGrantedDocumentUsers reports explicit user grants which were absent or
// blocked before the change. Job and qualification grants are not expanded.
func newlyGrantedDocumentUsers(
	before, after *documentsaccess.DocumentAccess,
	actorID int32,
) []int32 {
	previous := make(map[int32]bool)
	for _, user := range before.GetUsers() {
		if user.GetAccess() >= int32(documentsaccess.AccessLevel_ACCESS_LEVEL_VIEW) {
			previous[user.GetUserId()] = true
		}
	}
	result := make([]int32, 0)
	for _, user := range after.GetUsers() {
		id := user.GetUserId()
		if id > 0 && id != actorID && !previous[id] &&
			user.GetAccess() >= int32(documentsaccess.AccessLevel_ACCESS_LEVEL_VIEW) {
			previous[id] = true
			result = append(result, id)
		}
	}
	return result
}

// notifyDocumentAccessGrants runs only after the access change commits. Verify
// effective access again so a conflicting denial cannot leak the document.
func (s *Server) notifyDocumentAccessGrants(
	ctx context.Context,
	documentID int64,
	actorID int32,
	before *documentsaccess.DocumentAccess,
) {
	after, err := s.store.GetDocumentAccess(ctx, documentID)
	if err != nil {
		s.logger.Warn(
			"failed to load document access for notifications",
			zap.Int64("document_id", documentID),
			zap.Error(err),
		)
		return
	}
	for _, userID := range newlyGrantedDocumentUsers(before, after, actorID) {
		info, err := s.ui.GetUserInfo(ctx, userID)
		if err != nil {
			s.logger.Warn(
				"failed to resolve document notification recipient",
				zap.Int32("user_id", userID),
				zap.Error(err),
			)
			continue
		}
		allowed, err := s.canUserAccessDocument(
			ctx,
			documentID,
			info,
			documentsaccess.AccessLevel_ACCESS_LEVEL_VIEW,
		)
		if err != nil {
			s.logger.Warn(
				"failed to check document notification access",
				zap.Int32("user_id", userID),
				zap.Error(err),
			)
			continue
		}
		if !allowed {
			continue
		}
		entity := entityType
		n := notifi.NewUserNotification(notifi.UserNotificationParams{
			UserID:      userID,
			ActorUserID: &actorID,
			EntityType:  &entity,
			EntityID:    &documentID,
			Category:    notifications.NotificationCategory_NOTIFICATION_CATEGORY_DOCUMENT,
			Kind:        notifications.NotificationKind_NOTIFICATION_KIND_DOCUMENT_ACCESS_GRANTED,
			Type:        notifications.NotificationType_NOTIFICATION_TYPE_INFO,
			Title: &common.I18NItem{
				Key: "notifications.documents.document_access_granted.title",
			},
			Content: &common.I18NItem{
				Key: "notifications.documents.document_access_granted.content",
			},
			Data: &notifications.Data{
				Link: &notifications.Link{To: fmt.Sprintf("/documents/%d", documentID)},
			},
		})
		if err := s.notifi.NotifyUser(ctx, n); err != nil {
			s.logger.Warn(
				"failed to notify document access recipient",
				zap.Int32("user_id", userID),
				zap.Error(err),
			)
		}
	}
}
