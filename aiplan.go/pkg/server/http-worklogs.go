// Записи работ (worklog) задачи.
package server

import (
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	apicontext "github.com/aisa-it/aiplan/aiplan.go/pkg/api-context"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/apierrors"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dao"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dto"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/engine"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/policy"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/types"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v4"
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
	return r.WorkDate != nil &&
		r.SpentMinutes >= 1 && r.SpentMinutes <= worklogMaxMinutes &&
		utf8.RuneCountInString(r.Comment) <= worklogCommentMaxLength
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
// @Failure 403 {object} apierrors.DefinedError "Нет права записывать работу или записывать за другого"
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
	// День работы — по календарю того, кто записывает, поэтому и день создания
	// задачи берётся в его поясе.
	created := issue.CreatedAt.In((*time.Location)(&user.UserTimezone))
	if req.WorkDate.Time.Before(time.Date(created.Year(), created.Month(), created.Day(), 0, 0, 0, 0, time.UTC)) {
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
	return c.JSON(http.StatusCreated, worklog.ToDTO())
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
// @Failure 403 {object} apierrors.DefinedError "Ошибка: доступ запрещен"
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
