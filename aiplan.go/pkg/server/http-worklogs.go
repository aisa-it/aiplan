// Записи работ (worklog) задачи.
package server

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	tracker "github.com/aisa-it/aiplan/aiplan.go/pkg/activity-tracker"
	apicontext "github.com/aisa-it/aiplan/aiplan.go/pkg/api-context"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/apierrors"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dao"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dto"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/engine"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/policy"
	errStack "github.com/aisa-it/aiplan/aiplan.go/pkg/stack-error"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/types"
	actField "github.com/aisa-it/aiplan/aiplan.go/pkg/types/activities"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

const (
	worklogMaxMinutes       = 168 * 60
	worklogCommentMaxLength = 2000
	worklogPageMaxLimit     = 100
)

type WorklogCreateRequest struct {
	UserId       uuid.NullUUID     `json:"user_id" swaggertype:"string" extensions:"x-nullable"` // за кого; пусто — за себя
	WorkDate     *types.TargetDate `json:"work_date" swaggertype:"string"`                       // день работы, "2006-01-02", не раньше дня создания задачи
	SpentMinutes int               `json:"spent_minutes"`
	Comment      string            `json:"comment"`
}

// normalize приводит запрос к сохраняемому виду и сообщает, корректен ли он.
func (r *WorklogCreateRequest) normalize() bool {
	r.Comment = strings.TrimSpace(r.Comment)
	return r.WorkDate != nil && validWorklogMinutes(r.SpentMinutes) && validWorklogComment(r.Comment)
}

// WorklogUpdateRequest — правка записи работ: непереданное поле не меняется.
// Работника сменить нельзя, поэтому его в запросе нет.
type WorklogUpdateRequest struct {
	WorkDate     *types.TargetDate `json:"work_date" swaggertype:"string" extensions:"x-nullable"` // день работы, "2006-01-02", не раньше дня создания задачи
	SpentMinutes *int              `json:"spent_minutes" extensions:"x-nullable"`
	Comment      *string           `json:"comment" extensions:"x-nullable"`
}

// normalize приводит запрос к сохраняемому виду и сообщает, корректен ли он.
func (r *WorklogUpdateRequest) normalize() bool {
	if r.Comment != nil {
		*r.Comment = strings.TrimSpace(*r.Comment)
	}
	return (r.SpentMinutes == nil || validWorklogMinutes(*r.SpentMinutes)) &&
		(r.Comment == nil || validWorklogComment(*r.Comment))
}

func validWorklogMinutes(minutes int) bool {
	return minutes >= 1 && minutes <= worklogMaxMinutes
}

func validWorklogComment(comment string) bool {
	return utf8.RuneCountInString(comment) <= worklogCommentMaxLength
}

// worklogBeforeIssue сообщает, что день работы раньше дня создания задачи.
// День работы — по календарю того, кто записывает, поэтому и день создания
// задачи берётся в его поясе.
func worklogBeforeIssue(workDate time.Time, issue *dao.Issue, user *dao.User) bool {
	created := issue.CreatedAt.In((*time.Location)(&user.UserTimezone))
	return workDate.Before(time.Date(created.Year(), created.Month(), created.Day(), 0, 0, 0, 0, time.UTC))
}

// timeTrackingMiddleware отказывает в ручках записей работ, когда учёт времени
// в проекте выключен. Стоит после проверки прав: запрещённое действие
// получает ошибку прав, а не эту.
func (s *Services) timeTrackingMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		apiContext := apicontext.GetContext(c)
		project := apiContext.GetProject()
		if apiContext.Error() != nil {
			return EError(c, apiContext.Error())
		}
		if !project.TimeTrackingEnabled {
			return EErrorDefined(c, apierrors.ErrTimeTrackingDisabled)
		}
		return next(c)
	}
}

// findIssueWorklog ищет запись работ из адреса среди записей задачи: запись
// другой задачи не находится. Все три поля задачи — чтобы запрос шёл по индексу.
func (s *Services) findIssueWorklog(c echo.Context, issue *dao.Issue) (*dao.Worklog, error) {
	id, err := uuid.FromString(c.Param("worklogId"))
	if err != nil {
		return nil, apierrors.ErrWorklogNotFound
	}
	var worklog dao.Worklog
	if err := s.DB(c).Preload("User").
		Where("workspace_id = ? AND project_id = ? AND issue_id = ?", issue.WorkspaceId, issue.ProjectId, issue.ID).
		First(&worklog, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apierrors.ErrWorklogNotFound
		}
		return nil, err
	}
	return &worklog, nil
}

// trackWorklog пишет событие о записи работ в историю задачи. Запись уже
// сохранена, поэтому сбой истории клиенту не возвращается.
func (s *Services) trackWorklog(c echo.Context, issue *dao.Issue, user *dao.User, oldSnapshot, newSnapshot tracker.SnapshotI) {
	if err := s.snapshotTracker.TrackChanges(types.LayerIssue, oldSnapshot, newSnapshot, issue, user); err != nil {
		errStack.GetError(c, err)
	}
}

// createIssueWorklog godoc
// @id createIssueWorklog
// @Summary Задачи: запись работы
// @Description Записывает потраченное на задачу время. Исполнитель задачи записывает только за себя, администратор проекта — за любого участника проекта
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "ID или номер задачи"
// @Param data body WorklogCreateRequest true "Запись работы"
// @Success 201 {object} dto.Worklog "Созданная запись"
// @Failure 400 {object} apierrors.DefinedError "Некорректные данные, дата раньше создания задачи или пользователь не участник проекта"
// @Failure 403 {object} apierrors.DefinedError "Нет права записывать работу или записывать за другого; учёт времени в проекте выключен"
// @Failure 404 {object} apierrors.DefinedError "Задача не найдена"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/worklogs/ [post]
func (s *Services) createIssueWorklog(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	user := apiContext.GetUser()
	issue := apiContext.GetIssue()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	var req WorklogCreateRequest
	if err := c.Bind(&req); err != nil || !req.normalize() {
		return EErrorDefined(c, apierrors.ErrWorklogBadRequest)
	}
	if worklogBeforeIssue(req.WorkDate.Time, issue, user) {
		return EErrorDefined(c, apierrors.ErrWorklogBeforeIssue)
	}

	userId := uuid.NullUUID{UUID: user.ID, Valid: true}
	worklog := dao.Worklog{
		WorkspaceId:  issue.WorkspaceId,
		ProjectId:    issue.ProjectId,
		IssueId:      issue.ID,
		UserId:       user.ID,
		WorkDate:     req.WorkDate.Time,
		SpentMinutes: req.SpentMinutes,
		Comment:      req.Comment,
		CreatedById:  userId,
		UpdatedById:  userId,
	}
	if req.UserId.Valid {
		worklog.UserId = req.UserId.UUID
	}

	// За кого записывают, видно только по самой записи.
	if err := s.policy.Authorize(c.Request().Context(), engine.ActionIssueWorklogCreate, apiContext, policy.On(&worklog)); err != nil {
		return EErrorDefined(c, apierrors.ErrWorklogForbidden)
	}
	if _, ok := dao.IsProjectMember(s.DB(c), worklog.UserId, worklog.ProjectId); !ok {
		return EErrorDefined(c, apierrors.ErrProjectMemberNotFound)
	}

	if err := s.DB(c).Create(&worklog).Error; err != nil {
		return EError(c, err)
	}
	if err := s.DB(c).Preload("User").First(&worklog, "id = ?", worklog.ID).Error; err != nil {
		return EError(c, err)
	}
	s.trackWorklog(c, issue, user, nil, tracker.WorklogToSnapshot(&worklog))
	return c.JSON(http.StatusCreated, worklog.ToDTO())
}

// updateIssueWorklog godoc
// @id updateIssueWorklog
// @Summary Задачи: правка записи работы
// @Description Меняет день, время и комментарий записи работ; непереданное поле не меняется, работник не меняется. Править может тот, за кого запись, если он участник проекта не в роли гостя, и администратор проекта
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "ID или номер задачи"
// @Param worklogId path string true "ID записи работ"
// @Param data body WorklogUpdateRequest true "Изменяемые поля записи"
// @Success 200 {object} dto.Worklog "Запись после правки"
// @Failure 400 {object} apierrors.DefinedError "Некорректные данные или дата раньше создания задачи"
// @Failure 403 {object} apierrors.DefinedError "Нет права править эту запись; учёт времени в проекте выключен"
// @Failure 404 {object} apierrors.DefinedError "Задача или запись работ не найдена"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/worklogs/{worklogId}/ [patch]
func (s *Services) updateIssueWorklog(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	user := apiContext.GetUser()
	issue := apiContext.GetIssue()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	worklog, err := s.findIssueWorklog(c, issue)
	if err != nil {
		return EError(c, err)
	}
	// Чья запись, видно только по ней самой.
	if err := s.policy.Authorize(c.Request().Context(), engine.ActionIssueWorklogUpdate, apiContext, policy.On(worklog)); err != nil {
		return EErrorDefined(c, apierrors.ErrWorklogEditForbidden)
	}

	var req WorklogUpdateRequest
	if err := c.Bind(&req); err != nil || !req.normalize() {
		return EErrorDefined(c, apierrors.ErrWorklogBadRequest)
	}

	oldSnapshot := tracker.WorklogToSnapshot(worklog)
	changed := false
	if req.WorkDate != nil && !req.WorkDate.Time.Equal(worklog.WorkDate) {
		if worklogBeforeIssue(req.WorkDate.Time, issue, user) {
			return EErrorDefined(c, apierrors.ErrWorklogBeforeIssue)
		}
		worklog.WorkDate = req.WorkDate.Time
		changed = true
	}
	if req.SpentMinutes != nil && *req.SpentMinutes != worklog.SpentMinutes {
		worklog.SpentMinutes = *req.SpentMinutes
		changed = true
	}
	if req.Comment != nil && *req.Comment != worklog.Comment {
		worklog.Comment = *req.Comment
		changed = true
	}
	// Без изменений запись не трогается: ни отметки о правке, ни события в истории.
	if !changed {
		return c.JSON(http.StatusOK, worklog.ToDTO())
	}

	worklog.UpdatedById = uuid.NullUUID{UUID: user.ID, Valid: true}
	if err := s.DB(c).Model(worklog).
		Select("work_date", "spent_minutes", "comment", "updated_by_id", "updated_at").
		Updates(worklog).Error; err != nil {
		return EError(c, err)
	}
	s.trackWorklog(c, issue, user, oldSnapshot, tracker.WorklogToSnapshot(worklog))
	return c.JSON(http.StatusOK, worklog.ToDTO())
}

// deleteIssueWorklog godoc
// @id deleteIssueWorklog
// @Summary Задачи: удаление записи работы
// @Description Удаляет запись работ без возможности восстановления. Удалить может тот, за кого запись, если он участник проекта не в роли гостя, и администратор проекта
// @Tags Issues
// @Security ApiKeyAuth
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "ID или номер задачи"
// @Param worklogId path string true "ID записи работ"
// @Success 200 "Запись удалена"
// @Failure 403 {object} apierrors.DefinedError "Нет права удалять эту запись; учёт времени в проекте выключен"
// @Failure 404 {object} apierrors.DefinedError "Задача или запись работ не найдена"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/worklogs/{worklogId}/ [delete]
func (s *Services) deleteIssueWorklog(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	user := apiContext.GetUser()
	issue := apiContext.GetIssue()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	worklog, err := s.findIssueWorklog(c, issue)
	if err != nil {
		return EError(c, err)
	}
	if err := s.policy.Authorize(c.Request().Context(), engine.ActionIssueWorklogDelete, apiContext, policy.On(worklog)); err != nil {
		return EErrorDefined(c, apierrors.ErrWorklogEditForbidden)
	}

	if err := s.DB(c).Delete(worklog).Error; err != nil {
		return EError(c, err)
	}
	// Штатное событие удаления идентификатор не хранит, а без него не видно,
	// чья была запись, — поэтому событие собирается напрямую.
	if err := s.snapshotTracker.TrackVerb(types.LayerIssue, actField.VerbDeleted, issue, user,
		tracker.WithField(actField.Worklog.Field),
		tracker.WithOldVal(worklog.ActivityValue()),
		tracker.WithOldID(worklog.UserId),
	); err != nil {
		errStack.GetError(c, err)
	}
	return c.NoContent(http.StatusOK)
}

// getIssueWorklogList godoc
// @id getIssueWorklogList
// @Summary Задачи: записи работ
// @Description Возвращает записи работ задачи постранично: сначала поздние дни работы, внутри дня — последние внесённые
// @Tags Issues
// @Security ApiKeyAuth
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "ID или номер задачи"
// @Param offset query int false "Смещение" default(0)
// @Param limit query int false "Размер страницы, до 100" default(100)
// @Success 200 {object} dao.PaginationResponse{result=[]dto.Worklog} "Записи работ"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен; учёт времени в проекте выключен"
// @Failure 404 {object} apierrors.DefinedError "Задача не найдена"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/worklogs/ [get]
func (s *Services) getIssueWorklogList(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	issue := apiContext.GetIssue()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	offset, limit := 0, worklogPageMaxLimit
	if err := echo.QueryParamsBinder(c).
		Int("offset", &offset).
		Int("limit", &limit).
		BindError(); err != nil {
		return EError(c, err)
	}
	offset = max(offset, 0)
	if limit <= 0 || limit > worklogPageMaxLimit {
		limit = worklogPageMaxLimit
	}

	// Все три поля — чтобы запрос шёл по составному индексу.
	query := s.DB(c).Joins("User").
		Where("worklogs.workspace_id = ? AND worklogs.project_id = ? AND worklogs.issue_id = ?", issue.WorkspaceId, issue.ProjectId, issue.ID).
		Order("worklogs.work_date DESC, worklogs.created_at DESC")

	var worklogs []dao.Worklog
	res, err := dao.PaginationRequest(offset, limit, query, &worklogs)
	if err != nil {
		return EError(c, err)
	}

	result := make([]dto.Worklog, len(worklogs))
	for i := range worklogs {
		// Хуки присоединённых моделей gorm не вызывает, а AfterFind строит ссылку на аватар.
		if u := worklogs[i].User; u != nil {
			if err := u.AfterFind(s.DB(c)); err != nil {
				return EError(c, err)
			}
		}
		result[i] = *worklogs[i].ToDTO()
	}
	res.Result = result
	return c.JSON(http.StatusOK, res)
}
