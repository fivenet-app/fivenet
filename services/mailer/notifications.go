package mailer

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/common"
	maileraccess "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/mailer/access"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/notifications"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/userinfo"
	"github.com/fivenet-app/fivenet/v2026/pkg/notifi"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
)

// Find candidates from positive grants; the access engine resolves denials.
func mailNotificationCandidatesStatement(
	emailID, threadID int64,
	senderAddress string,
) mysql.SelectStatement {
	u := table.FivenetUser
	c := table.FivenetMailerEmailsVisibilityCreator
	v := table.FivenetMailerEmailsVisibilitySubject
	su := table.FivenetACLSubjectUsers
	sq := table.FivenetACLSubjectQualifications
	qr := table.FivenetQualificationsResultSuccessMap
	j := table.FivenetACLSubjectJobGradeScopes
	ua := table.FivenetUserAccounts
	a := table.FivenetAccounts
	e := table.FivenetMailerEmails
	st := table.FivenetMailerThreadsState
	b := table.FivenetMailerSettingsBlocked
	grant := mysql.AND(
		v.TargetID.EQ(mysql.Int64(emailID)),
		v.Effect.IS_TRUE(),
		v.Access.GT_EQ(mysql.Int32(int32(maileraccess.AccessLevel_ACCESS_LEVEL_READ))),
	)
	creator := mysql.EXISTS(
		c.SELECT(mysql.Int(1)).WHERE(c.TargetID.EQ(mysql.Int64(emailID)).AND(c.CreatorID.EQ(u.ID))),
	)
	direct := mysql.EXISTS(
		v.SELECT(mysql.Int(1)).
			FROM(v.INNER_JOIN(su, su.SubjectID.EQ(v.SubjectID))).
			WHERE(grant.AND(su.UserID.EQ(u.ID))),
	)
	qualification := mysql.EXISTS(
		v.SELECT(mysql.Int(1)).
			FROM(v.INNER_JOIN(sq, sq.SubjectID.EQ(v.SubjectID)).INNER_JOIN(qr, qr.QualificationID.EQ(sq.QualificationID))).
			WHERE(grant.AND(qr.UserID.EQ(u.ID))),
	)
	job := mysql.EXISTS(
		v.SELECT(mysql.Int(1)).
			FROM(v.INNER_JOIN(j, j.SubjectID.EQ(v.SubjectID))).
			WHERE(grant.AND(j.Job.EQ(u.Job)).AND(j.MinimumGrade.LT_EQ(u.JobGrade))),
	)
	account := mysql.EXISTS(
		ua.SELECT(mysql.Int(1)).
			FROM(ua.INNER_JOIN(a, a.ID.EQ(ua.AccountID))).
			WHERE(ua.UserID.EQ(u.ID).AND(a.Enabled.IS_TRUE()).AND(a.DeletedAt.IS_NULL())),
	)
	mailbox := mysql.EXISTS(
		e.SELECT(mysql.Int(1)).
			WHERE(e.ID.EQ(mysql.Int64(emailID)).AND(e.DeletedAt.IS_NULL()).AND(mysql.OR(e.Deactivated.IS_FALSE(), e.Deactivated.IS_NULL()))),
	)
	muted := mysql.EXISTS(
		st.SELECT(mysql.Int(1)).
			WHERE(st.ThreadID.EQ(mysql.Int64(threadID)).AND(st.EmailID.EQ(mysql.Int64(emailID))).AND(st.Muted.IS_TRUE())),
	)
	blocked := mysql.EXISTS(
		b.SELECT(mysql.Int(1)).
			WHERE(b.EmailID.EQ(mysql.Int64(emailID)).AND(b.TargetEmail.EQ(mysql.String(senderAddress)))),
	)
	return u.SELECT(u.ID.AS("user_id"), mysql.COALESCE(u.Job, mysql.String("")).AS("job"), mysql.COALESCE(u.JobGrade, mysql.Int32(0)).AS("job_grade")).
		WHERE(mysql.AND(u.DeletedAt.IS_NULL(), mysql.OR(u.Disabled.IS_FALSE(), u.Disabled.IS_NULL()), mysql.OR(creator, direct, qualification, job), account, mailbox, muted.IS_FALSE(), blocked.IS_FALSE())).
		ORDER_BY(u.ID.ASC()).
		DISTINCT()
}

func (s *Server) prepareMessageNotifications(
	ctx context.Context,
	db qrm.DB,
	actorID int32,
	messageID, threadID int64,
	senderAddress string,
	emailIDs []int64,
) ([]func(context.Context) error, error) {
	// Sort a copy to choose a stable mailbox for users with access to several.
	ids := append([]int64(nil), emailIDs...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	seen := make(map[int32]bool)
	var publishers []func(context.Context) error
	for _, emailID := range ids {
		var candidateRows []struct {
			UserID   int32  `alias:"user_id"`
			Job      string `alias:"job"`
			JobGrade int32  `alias:"job_grade"`
		}
		if err := mailNotificationCandidatesStatement(
			emailID,
			threadID,
			senderAddress,
		).QueryContext(ctx, db, &candidateRows); err != nil &&
			!errors.Is(err, qrm.ErrNoRows) {
			return nil, fmt.Errorf("list mail notification recipients: %w", err)
		}
		candidates := make([]*userinfo.UserInfo, 0, len(candidateRows))
		for _, row := range candidateRows {
			candidates = append(
				candidates,
				&userinfo.UserInfo{UserId: row.UserID, Job: row.Job, JobGrade: row.JobGrade},
			)
		}
		for _, user := range candidates {
			if user.GetUserId() == actorID || seen[user.GetUserId()] {
				continue
			}
			var visibleIDs []int64
			stmt := s.access.VisibleIDsStatement(
				user,
				int32(maileraccess.AccessLevel_ACCESS_LEVEL_READ),
				false,
				emailID,
			)
			if err := stmt.QueryContext(
				ctx,
				db,
				&visibleIDs,
			); err != nil &&
				!errors.Is(err, qrm.ErrNoRows) {
				return nil, fmt.Errorf("check mail notification access: %w", err)
			}
			if len(visibleIDs) == 0 {
				continue
			}
			entity := "mailer.message"
			n := notifi.NewUserNotification(notifi.UserNotificationParams{
				UserID:      user.GetUserId(),
				ActorUserID: &actorID,
				EntityType:  &entity,
				EntityID:    &messageID,
				Category:    notifications.NotificationCategory_NOTIFICATION_CATEGORY_MAILER,
				Kind:        notifications.NotificationKind_NOTIFICATION_KIND_MAILER_MESSAGE_RECEIVED,
				Type:        notifications.NotificationType_NOTIFICATION_TYPE_INFO,
				Title:       &common.I18NItem{Key: "notifications.mailer.message_received.title"},
				Content:     &common.I18NItem{Key: "notifications.mailer.message_received.content"},
				Data: &notifications.Data{
					Link: &notifications.Link{
						To: fmt.Sprintf("/mail?email=%d&thread=%d", emailID, threadID),
					},
				},
			})
			publish, err := s.notif.PrepareUserNotification(ctx, db, n)
			if err != nil {
				return nil, fmt.Errorf("prepare mail notification: %w", err)
			}
			seen[user.GetUserId()] = true
			publishers = append(publishers, publish)
		}
	}
	return publishers, nil
}
