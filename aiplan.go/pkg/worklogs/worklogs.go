// Package worklogs — правила записей работ, общие для REST и MCP.
package worklogs

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/apierrors"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dao"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/engine"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/policy"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/types"
	"github.com/gofrs/uuid"
)

const (
	maxMinutes       = 168 * 60
	commentMaxLength = 2000
)

// Input — данные новой записи работ.
type Input struct {
	UserId       uuid.NullUUID     `json:"user_id" swaggertype:"string" extensions:"x-nullable"` // за кого; пусто — за себя
	WorkDate     *types.TargetDate `json:"work_date" swaggertype:"string"`                       // день работы, "2006-01-02", не раньше дня создания задачи
	SpentMinutes int               `json:"spent_minutes"`
	Comment      string            `json:"comment"`
}

// ParseInput разбирает запись работ из уже раскодированного JSON.
// nil означает, что записи нет.
func ParseInput(raw any) (*Input, error) {
	if raw == nil {
		return nil, nil
	}
	body, err := json.Marshal(raw)
	if err != nil {
		return nil, apierrors.ErrWorklogBadRequest
	}
	var in Input
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, apierrors.ErrWorklogBadRequest
	}
	return &in, nil
}

// Build собирает запись работ задачи, которую вносит actor.
func (in *Input) Build(issue *dao.Issue, actor *dao.User) (*dao.Worklog, error) {
	comment := strings.TrimSpace(in.Comment)
	if in.WorkDate == nil || !ValidMinutes(in.SpentMinutes) || !ValidComment(comment) {
		return nil, apierrors.ErrWorklogBadRequest
	}
	if BeforeIssue(in.WorkDate.Time, issue, actor) {
		return nil, apierrors.ErrWorklogBeforeIssue
	}
	actorId := uuid.NullUUID{UUID: actor.ID, Valid: true}
	worklog := &dao.Worklog{
		WorkspaceId:  issue.WorkspaceId,
		ProjectId:    issue.ProjectId,
		IssueId:      issue.ID,
		UserId:       actor.ID,
		WorkDate:     in.WorkDate.Time,
		SpentMinutes: in.SpentMinutes,
		Comment:      comment,
		CreatedById:  actorId,
		UpdatedById:  actorId,
	}
	if in.UserId.Valid {
		worklog.UserId = in.UserId.UUID
	}
	return worklog, nil
}

func ValidMinutes(minutes int) bool {
	return minutes >= 1 && minutes <= maxMinutes
}

func ValidComment(comment string) bool {
	return utf8.RuneCountInString(comment) <= commentMaxLength
}

// BeforeIssue сообщает, что день работы раньше дня создания задачи.
// День работы — по календарю того, кто записывает, поэтому и день создания
// задачи берётся в его поясе.
func BeforeIssue(workDate time.Time, issue *dao.Issue, user *dao.User) bool {
	created := issue.CreatedAt.In((*time.Location)(&user.UserTimezone))
	return workDate.Before(time.Date(created.Year(), created.Month(), created.Day(), 0, 0, 0, 0, time.UTC))
}

// ForIssueUpdate проверяет запись работ, приложенную к правке задачи, и
// возвращает её готовой к сохранению; nil — сохранять нечего.
// isClosing — правка переводит задачу из открытого статуса в закрытый.
func ForIssueUpdate(ctx context.Context, enforcer *policy.Enforcer, subject engine.Subject, in *Input, isClosing bool) (*dao.Worklog, error) {
	project := subject.Project()
	if err := checkMode(project, in, isClosing); err != nil || in == nil {
		return nil, err
	}

	worklog, err := in.Build(subject.Issue(), subject.User())
	if err != nil {
		return nil, err
	}
	// Обязательную запись за себя вносит каждый, кому разрешили сменить
	// статус: иначе он не смог бы закрыть задачу.
	if !project.WorklogRequired() || worklog.UserId != subject.User().ID {
		if err := enforcer.Authorize(ctx, engine.ActionIssueWorklogCreate, subject, policy.On(worklog)); err != nil {
			return nil, apierrors.ErrWorklogForbidden
		}
	}
	if _, ok := dao.IsProjectMember(subject.DB(), worklog.UserId, worklog.ProjectId); !ok {
		return nil, apierrors.ErrProjectMemberNotFound
	}
	return worklog, nil
}

// checkMode проверяет, нужна ли запись работ и уместна ли она при этой правке.
func checkMode(project *dao.Project, in *Input, isClosing bool) error {
	switch {
	case in == nil && isClosing && project.WorklogRequired():
		return apierrors.ErrWorklogRequired
	case in != nil && !project.TimeTrackingEnabled:
		return apierrors.ErrTimeTrackingDisabled
	case in != nil && !isClosing:
		return apierrors.ErrWorklogWithoutClosing
	}
	return nil
}
