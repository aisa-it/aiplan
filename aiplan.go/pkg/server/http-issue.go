// Пакет предоставляет функциональность для работы со связанными задачами в системе управления проектами. Он включает в себя операции добавления, удаления и получения списка связанных задач, а также поддержку загрузки и экспорта вложений для этих задач. Также реализована поддержка получения PDF-версии задачи.
//
// Основные возможности:
//   - Добавление связанных задач к задаче.
//   - Удаление связанных задач из задачи.
//   - Получение списка связанных задач.
//   - Загрузка вложений для задачи.
//   - Экспорт задачи в PDF-формат.
package server

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	apicontext "github.com/aisa-it/aiplan/aiplan.go/pkg/api-context"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/apierrors"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/export"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/limiter"
	errStack "github.com/aisa-it/aiplan/aiplan.go/pkg/stack-error"
	actField "github.com/aisa-it/aiplan/aiplan.go/pkg/types/activities"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/utils"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/worklogs"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/search"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/types"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/dto"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/notifications"

	tracker "github.com/aisa-it/aiplan/aiplan.go/pkg/activity-tracker"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dao"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/engine"
	filestorage "github.com/aisa-it/aiplan/aiplan.go/pkg/file-storage"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/policy"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v4"
	tusd "github.com/tus/tusd/v2/pkg/handler"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	commentsCooldown = types.CommentsCooldown

	descriptionLockTime = time.Minute * 15
)

// AddIssueServices - добавление сервисов задач
func (s *Services) AddIssueServices(g *echo.Group) {
	issueGroup := g.Group("workspaces/:workspaceSlug/projects/:projectId/issues/:issueIdOrSeq",
		s.WorkspaceMiddleware,
		s.LastVisitedWorkspaceMiddleware,
		s.ProjectMiddleware,
		s.ProjectArchivedMiddleware,
		s.FindIssueByIdOrSeqMiddleware,
	)

	s.route(g, http.MethodPost, "issues/search/", engine.ActionIssueSearch, s.getIssueList)
	s.route(g, http.MethodPost, "issues/search/export/", engine.ActionIssueExport, s.exportIssueList)
	s.route(g, http.MethodGet, "search/", engine.ActionIssueSearch, s.searchIssues)
	s.route(g, http.MethodGet, "search/export/", engine.ActionIssueExport, s.exportSearchIssues)

	s.issueRoute(issueGroup, http.MethodGet, "/", engine.ActionIssueView, s.getIssue)
	s.issueRoute(issueGroup, http.MethodPatch, "/", engine.ActionIssueUpdate, s.updateIssue)
	s.issueRoute(issueGroup, http.MethodDelete, "/", engine.ActionIssueDelete, s.deleteIssue)

	s.issueRoute(issueGroup, http.MethodGet, "/available-states/", engine.ActionIssueView, s.getAvailableStates)
	s.issueRoute(issueGroup, http.MethodGet, "/permissions/", engine.ActionIssueView, s.getIssuePermissions)

	s.issueRoute(issueGroup, http.MethodGet, "/sub-issues/", engine.ActionIssueView, s.getSubIssueList)
	s.issueRoute(issueGroup, http.MethodPost, "/sub-issues/", engine.ActionIssueRelationManage, s.addSubIssueList)
	s.issueRoute(issueGroup, http.MethodPost, "/sub-issues/:subIssueId/up/", engine.ActionIssueRelationManage, s.moveSubIssueUp)
	s.issueRoute(issueGroup, http.MethodPost, "/sub-issues/:subIssueId/down/", engine.ActionIssueRelationManage, s.moveSubIssueDown)

	s.issueRoute(issueGroup, http.MethodGet, "/sub-issues/available/", engine.ActionIssueView, s.getAvailableSubIssueList)
	s.issueRoute(issueGroup, http.MethodGet, "/parent-issues/available/", engine.ActionIssueView, s.getAvailableParentIssueList)
	s.issueRoute(issueGroup, http.MethodGet, "/blocks-issues/available/", engine.ActionIssueView, s.getAvailableBlocksIssueList)
	s.issueRoute(issueGroup, http.MethodGet, "/blockers-issues/available/", engine.ActionIssueView, s.getAvailableBlockersIssueList)
	s.issueRoute(issueGroup, http.MethodGet, "/linked-issues/available/", engine.ActionIssueView, s.getAvailableLinkedIssueList)

	s.issueRoute(issueGroup, http.MethodGet, "/issue-links/", engine.ActionIssueView, s.getIssueLinkList)
	s.issueRoute(issueGroup, http.MethodPost, "/issue-links/", engine.ActionIssueLinkManage, s.createIssueLink)
	s.issueRoute(issueGroup, http.MethodPatch, "/issue-links/:linkId/", engine.ActionIssueLinkManage, s.updateIssueLink)
	s.issueRoute(issueGroup, http.MethodDelete, "/issue-links/:linkId/", engine.ActionIssueLinkManage, s.deleteIssueLink)

	s.issueRoute(issueGroup, http.MethodGet, "/history/", engine.ActionIssueViewActivity, s.getIssueHistoryList)

	s.issueRoute(issueGroup, http.MethodGet, "/comments/", engine.ActionIssueCommentView, s.getIssueCommentList)
	s.issueRoute(issueGroup, http.MethodPost, "/comments/", engine.ActionIssueCommentCreate, s.createIssueComment)
	s.issueRoute(issueGroup, http.MethodGet, "/comments/:commentId/", engine.ActionIssueCommentView, s.getIssueComment)
	s.issueRoute(issueGroup, http.MethodGet, "/comments/:commentId/history/", engine.ActionIssueCommentView, s.getIssueCommentUpdateList)
	s.issueRoute(issueGroup, http.MethodPatch, "/comments/:commentId/", engine.ActionIssueCommentUpdate, s.updateIssueComment)
	s.issueRoute(issueGroup, http.MethodDelete, "/comments/:commentId/", engine.ActionIssueCommentDelete, s.deleteIssueComment)

	s.issueRoute(issueGroup, http.MethodPost, "/comments/:commentId/reactions/", engine.ActionIssueCommentReact, s.addCommentReaction)
	s.issueRoute(issueGroup, http.MethodDelete, "/comments/:commentId/reactions/:reaction", engine.ActionIssueCommentReact, s.removeCommentReaction)

	s.issueRoute(issueGroup, http.MethodGet, "/activities/", engine.ActionIssueViewActivity, s.getIssueActivityList)

	s.issueRoute(issueGroup, http.MethodGet, "/worklogs/", engine.ActionIssueWorklogView, s.getIssueWorklogList, s.timeTrackingMiddleware)
	s.issueRoute(issueGroup, http.MethodPost, "/worklogs/", engine.ActionIssueWorklogCreate, s.createIssueWorklog, s.timeTrackingMiddleware)
	s.issueRoute(issueGroup, http.MethodPatch, "/worklogs/:worklogId/", engine.ActionIssueWorklogUpdate, s.updateIssueWorklog, s.timeTrackingMiddleware)
	s.issueRoute(issueGroup, http.MethodDelete, "/worklogs/:worklogId/", engine.ActionIssueWorklogDelete, s.deleteIssueWorklog, s.timeTrackingMiddleware)

	s.issueRoute(issueGroup, http.MethodGet, "/issue-attachments/", engine.ActionIssueAttachmentView, s.getIssueAttachmentList)
	s.issueRoute(issueGroup, http.MethodPost, "/issue-attachments/", engine.ActionIssueAttachmentAdd, s.createIssueAttachments)
	s.issueRoute(issueGroup, http.MethodGet, "/issue-attachments/all/", engine.ActionIssueExport, s.downloadIssueAttachments)
	// Право на удаление вложения проверяется один раз — в обработчике, по
	// самому вложению: правило движка может зависеть от автора вложения, а
	// проверка до объекта не знает, чьё вложение удаляют.
	s.route(issueGroup, http.MethodDelete, "/issue-attachments/:attachmentId/", engine.ActionIssueAttachmentDelete, s.deleteIssueAttachment)

	s.issueRoute(issueGroup, http.MethodGet, "/linked-issues/", engine.ActionIssueView, s.getIssueLinkedIssueList)
	s.issueRoute(issueGroup, http.MethodPost, "/linked-issues/", engine.ActionIssueRelationManage, s.addIssueLinkedIssueList)

	s.issueRoute(issueGroup, http.MethodGet, "/pdf/", engine.ActionIssueExport, s.getIssuePdf)

	s.issueRoute(issueGroup, http.MethodPost, "/description-lock/", engine.ActionIssueDescriptionLock, s.issueDescriptionLock)
	s.issueRoute(issueGroup, http.MethodPost, "/description-unlock/", engine.ActionIssueDescriptionLock, s.issueDescriptionUnlock)

	s.issueRoute(issueGroup, http.MethodPost, "/pin/", engine.ActionIssuePin, s.issuePin)
	s.issueRoute(issueGroup, http.MethodPost, "/unpin/", engine.ActionIssuePin, s.issueUnpin)

	g.Any("attachments/tus/*", s.storage.GetTUSHandler(cfg, "/api/auth/attachments/tus/", s.attachmentsUploadValidator, s.attachmentsPostUploadHook))

	// Issue Properties (значения полей задачи)
	s.issueRoute(issueGroup, http.MethodGet, "/properties/", engine.ActionIssueView, s.getIssueProperties)
	s.issueRoute(issueGroup, http.MethodPost, "/properties/:templateId/", engine.ActionIssueSetProperty, s.setIssueProperty)
	s.issueRoute(issueGroup, http.MethodGet, "/properties/:templateId/available-values/", engine.ActionIssueView, s.getAvailablePropertyValues)
}

func (s *Services) attachmentsUploadValidator(hook tusd.HookEvent) (tusd.HTTPResponse, tusd.FileInfoChanges, error) {
	entityType, tOk := hook.Upload.MetaData["entity_type"]
	issueId, iOk := hook.Upload.MetaData["issue_id"]
	docId, dOk := hook.Upload.MetaData["doc_id"]
	fileName, fOk := hook.Upload.MetaData["file_name"]

	var filteredMetadata tusd.MetaData

	req := http.Request{Header: hook.HTTPRequest.Header}
	accessCookie, _ := req.Cookie("access_token")
	if accessCookie == nil {
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, apierrors.ErrGeneric.TusdError()
	}
	user_id, err := getUserIdFromJWT(accessCookie.Value)
	if err != nil {
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, apierrors.ErrGeneric.TusdError()
	}

	if !tOk {
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, apierrors.ErrGeneric.TusdError()
	}

	if hook.Upload.Size > 20*1024*1024*1024 {
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, apierrors.ErrAttachmentIsTooBig.TusdError()
	}

	// Право на вложение решает движок, как и в HTTP-ручках вложений;
	// apicontext здесь нет, субъект собирается по сущности.
	var user dao.User
	if err := s.db.Where("id = ?", user_id).First(&user).Error; err != nil {
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, apierrors.ErrGeneric.TusdError()
	}

	switch entityType {
	case "issue":
		if !(iOk && fOk) {
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, apierrors.ErrAttachmentsIncorrectMetadata.TusdError()
		}
		var issue dao.Issue
		if err := s.db.Joins("Project").Preload("Assignees").Where("issues.id = ?", issueId).First(&issue).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, apierrors.ErrIssueNotFound.TusdError()
			}
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, apierrors.ErrGeneric.TusdError()
		}
		subject, err := apicontext.LoadIssueSubject(s.db, &user, &issue)
		if err != nil {
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, apierrors.ErrNotEnoughRights.TusdError()
		}
		upload := s.attachmentUpload(s.db, issue.ID, fileName, hook.Upload.MetaData["file_type"], hook.Upload.Size)
		if err := s.policy.Authorize(context.Background(), engine.ActionIssueAttachmentAdd, subject, policy.On(upload)); err != nil {
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, apierrors.ErrNotEnoughRights.TusdError()
		}

		filteredMetadata = tusd.MetaData{
			"issue_id":  issue.ID.String(),
			"user_id":   user.ID.String(),
			"file_name": fileName,
			"filetype":  hook.Upload.MetaData["file_type"], // Passed as content-type to minio, https://github.com/mackinleysmith/tusd/blob/d95c0d59ba14a202fbcd8556b5435fef3cb96040/pkg/s3store/s3store.go#L334
		}
	case "doc":
		if !(dOk && fOk) {
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, apierrors.ErrAttachmentsIncorrectMetadata.TusdError()
		}
		var doc dao.Doc
		if err := s.db.Joins("Workspace").Preload("AccessRules").Where("docs.id = ?", docId).First(&doc).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, apierrors.ErrDocNotFound.TusdError()
			}
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, apierrors.ErrGeneric.TusdError()
		}
		subject, err := apicontext.LoadDocSubject(s.db, &user, &doc)
		if err != nil {
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, apierrors.ErrNotEnoughRights.TusdError()
		}
		if err := s.policy.Authorize(context.Background(), engine.ActionDocAttachmentAdd, subject); err != nil {
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, apierrors.ErrNotEnoughRights.TusdError()
		}

		filteredMetadata = tusd.MetaData{
			"doc_id":    doc.ID.String(),
			"user_id":   user.ID.String(),
			"file_name": fileName,
			"filetype":  hook.Upload.MetaData["file_type"],
		}
	default:
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, apierrors.ErrGeneric.TusdError()
	}

	return tusd.HTTPResponse{}, tusd.FileInfoChanges{ID: dao.GenID(), MetaData: filteredMetadata}, nil
}

func (s *Services) attachmentsPostUploadHook(event tusd.HookEvent) {
	assetName, err := uuid.FromString(strings.Split(event.Upload.ID, "+")[0])
	if err != nil {
		slog.ErrorContext(event.Context, "Parse uploaded file id", "id", event.Upload.ID, "err", err)
		return
	}
	userId := event.Upload.MetaData["user_id"]
	issueId, iOk := event.Upload.MetaData["issue_id"]
	docId, dOk := event.Upload.MetaData["doc_id"]
	fileName := event.Upload.MetaData["file_name"]
	fileType := event.Upload.MetaData["fileType"]

	var user dao.User
	if err := s.RawDB().Where("id = ?", userId).First(&user).Error; err != nil {
		slog.ErrorContext(event.Context, "Find new attachment user", "err", err)
		return
	}

	if iOk {
		var issue dao.Issue
		if err := s.RawDB().Select("issues.id", "issues.workspace_id", "issues.project_id").Joins("Project").Where("issues.id = ?", issueId).First(&issue).Error; err != nil {
			slog.ErrorContext(event.Context, "Find issue for attachment", "issueId", issueId, "err", err)
			return
		}

		userID := uuid.NullUUID{UUID: user.ID, Valid: true}
		issueAttachment := dao.IssueAttachment{
			Id:          dao.GenUUID(),
			CreatedAt:   time.Now(),
			UpdatedAt:   time.Now(),
			CreatedById: userID,
			UpdatedById: userID,
			AssetId:     assetName,
			IssueId:     issue.ID,
			ProjectId:   issue.ProjectId,
			WorkspaceId: issue.WorkspaceId,
		}

		fa := dao.FileAsset{
			Id:          assetName,
			CreatedById: userID,
			WorkspaceId: uuid.NullUUID{UUID: issue.WorkspaceId, Valid: true},
			Name:        fileName,
			FileSize:    int(event.Upload.Size),
			ContentType: utils.ResolveContentType(fileName, fileType),
		}

		if err := s.RawDB().Transaction(func(tx *gorm.DB) error {
			if err := tx.Create(&fa).Error; err != nil {
				return err
			}

			if err := tx.Create(&issueAttachment).Error; err != nil {
				return err
			}
			return nil
		}); err != nil {
			slog.ErrorContext(event.Context, "Save attachment info to db", "err", err)
			return
		}
		issueAttachment.Asset = &fa
		newSnapshot := tracker.AttachmentToSnapshot(&issueAttachment)
		err = s.snapshotTracker.TrackChanges(types.LayerIssue, nil, newSnapshot, &issue, &user)
		if err != nil {
			slog.Error("Error create activities issue attachment", "err", err)
		}

	} else if dOk {
		var doc dao.Doc
		if err := s.RawDB().Select("docs.id", "docs.workspace_id").Joins("Workspace").Where("docs.id = ?", docId).First(&doc).Error; err != nil {
			slog.ErrorContext(event.Context, "Find doc for attachment", "docId", docId, "err", err)
			return
		}

		userID := uuid.NullUUID{UUID: user.ID, Valid: true}
		docAttachment := dao.DocAttachment{
			Id:          dao.GenUUID(),
			CreatedAt:   time.Now(),
			UpdatedAt:   time.Now(),
			CreatedById: userID,
			UpdatedById: userID,
			AssetId:     assetName,
			DocId:       doc.ID,
			WorkspaceId: doc.WorkspaceId,
		}

		fa := dao.FileAsset{
			Id:          assetName,
			CreatedById: userID,
			WorkspaceId: uuid.NullUUID{UUID: doc.WorkspaceId, Valid: true},
			Name:        fileName,
			FileSize:    int(event.Upload.Size),
		}

		if err := s.RawDB().Transaction(func(tx *gorm.DB) error {
			if err := tx.Create(&fa).Error; err != nil {
				return err
			}

			if err := tx.Create(&docAttachment).Error; err != nil {
				return err
			}
			return nil
		}); err != nil {
			slog.ErrorContext(event.Context, "Save attachment info to db", "err", err)
			return
		}

		docAttachment.Asset = &fa
		newSnapshot := tracker.AttachmentToSnapshot(&docAttachment)
		err = s.snapshotTracker.TrackChanges(types.LayerDoc, nil, newSnapshot, &doc, &user)
		if err != nil {
			slog.Error("Error create activities doc attachment", "err", err)
		}
	}
}

// ############# Issue search middleware ###################

func (s *Services) FindIssueByIdOrSeqMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		apiContext := apicontext.GetContext(c)
		project := apiContext.GetProject()
		if apiContext.Error() != nil {
			return EError(c, apiContext.Error())
		}

		exists, err := dao.IsIssueExists(s.DB(c), project.ID, c.Param("issueIdOrSeq"))
		if err != nil {
			return EError(c, err)
		}
		if !exists {
			return EErrorDefined(c, apierrors.ErrIssueNotFound)
		}

		return next(c)
	}
}

// ############# Issue methods ###################

// getIssueList godoc
// @id getIssueList
// @Summary Задачи: поиск задач
// @Description Выполняет поиск задач с использованием фильтров и сортировки
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param hide_sub_issues query bool false "Выключить подзадачи" default(false)
// @Param order_by query string false "Поле для сортировки" default("sequence_id") enum(id, created_at, updated_at, name, priority, target_date, sequence_id, state, labels, sub_issues_count, link_count, attachment_count, linked_issues_count, assignees, watchers, author, search_rank)
// @Param group_by query string false "Поле для группировки: priority, author, state, labels, assignees, watchers, project или property:<uuid шаблона кастомного поля>" default("")
// @Param offset query int false "Смещение для пагинации" default(-1)
// @Param limit query int false "Лимит записей" default(100)
// @Param desc query bool false "Сортировка по убыванию" default(true)
// @Param only_count query bool false "Вернуть только количество" default(false)
// @Param only_active query bool false "Вернуть только активные задачи" default(false)
// @Param only_pinned query bool false "Вернуть только закрепленные задачи" default(false)
// @Param stream query bool false "Ответ ввиде стриминга json сгруппированных таблиц, работает только при группировке" default(false)
// @Param include_properties query bool false "Подкачать в задачи значения дополнительных параметров (properties) для колонок таблицы" default(false)
// @Param filters body types.IssuesListFilters false "Фильтры для поиска задач"
// @Success 200 {object} dto.IssueSearchResult "Результат поиска задач"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/issues/search [post]
func (s *Services) getIssueList(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	scope := engine.IssueScope{Subject: apiContext, Kind: engine.ScopeGlobal}

	// Сущности режима загружаются заранее: ошибка загрузки должна вернуться
	// клиенту, а спринт движку нужен вместе с задачами.
	switch {
	case c.Param("projectId") != "":
		scope.Kind = engine.ScopeProject
		apiContext.GetProjectMember()
	case c.Param("sprintId") != "":
		scope.Kind = engine.ScopeSprint
		apiContext.GetSprint(apicontext.WithSprintIssues())
	}
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	searchParams, err := types.ParseSearchParams(c)
	if err != nil {
		return EError(c, err)
	}
	scope.Params = searchParams

	// Для streaming режима создаем callback
	var streamCallback search.StreamCallback
	if searchParams.Stream && searchParams.GroupByParam != "" {
		c.Response().Header().Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		c.Response().WriteHeader(http.StatusOK)
		enc := json.NewEncoder(c.Response())

		streamCallback = func(group dto.IssuesGroupResponse) error {
			if err := enc.Encode(group); err != nil {
				return err
			}
			c.Response().Flush()
			return nil
		}
	}

	// Валидация
	if searchParams.Limit > 100 {
		return EErrorDefined(c, apierrors.ErrLimitTooHigh)
	}

	result, err := s.search.GetIssueListData(c.Request().Context(), s.DB(c), scope, streamCallback)
	if err != nil {
		if definedErr, ok := err.(apierrors.DefinedError); ok {
			return EErrorDefined(c, definedErr)
		}
		return EError(c, err)
	}

	// Для streaming режима данные уже отправлены
	if streamCallback != nil {
		return nil
	}

	return c.JSON(http.StatusOK, result)
}

// exportIssueList godoc
// @id exportIssueList
// @Summary Задачи: экспорт задач в CSV
// @Description Экспортирует задачи в ZIP архив с CSV файлами. При группировке создаётся отдельный CSV файл для каждой группы.
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce application/zip
// @Param hide_sub_issues query bool false "Выключить подзадачи" default(false)
// @Param order_by query string false "Поле для сортировки" default("sequence_id") enum(id, created_at, updated_at, name, priority, target_date, sequence_id, state, labels, sub_issues_count, link_count, attachment_count, linked_issues_count, assignees, watchers, author, search_rank)
// @Param group_by query string false "Поле для группировки: priority, author, state, labels, assignees, watchers, project или property:<uuid шаблона кастомного поля>" default("")
// @Param offset query int false "Смещение для пагинации" default(-1)
// @Param limit query int false "Лимит записей" default(100)
// @Param desc query bool false "Сортировка по убыванию" default(true)
// @Param only_active query bool false "Вернуть только активные задачи" default(false)
// @Param only_pinned query bool false "Вернуть только закрепленные задачи" default(false)
// @Param include_properties query bool false "Добавить колонки дополнительных параметров задач" default(false)
// @Param filters body types.IssuesListFilters false "Фильтры для поиска задач"
// @Success 200 {file} binary "ZIP архив с CSV файлами"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/issues/search/export/ [post]
func (s *Services) exportIssueList(c echo.Context) error {
	apiContext := apicontext.GetContext(c)

	searchParams, err := types.ParseSearchParams(c)
	if err != nil {
		return EError(c, err)
	}
	searchParams.LightSearch = false
	searchParams.Offset = 0
	searchParams.Limit = issueExportLimit

	var includeProperties bool
	if err := echo.QueryParamsBinder(c).Bool("include_properties", &includeProperties).BindError(); err != nil {
		return EError(c, err)
	}

	result, err := s.search.GetIssueListData(c.Request().Context(), s.DB(c), engine.IssueScope{
		Subject: apiContext,
		Kind:    engine.ScopeGlobal,
		Params:  searchParams,
	}, nil)
	if err != nil {
		if definedErr, ok := err.(apierrors.DefinedError); ok {
			return EErrorDefined(c, definedErr)
		}
		return EError(c, err)
	}

	var propsData *exportPropertiesData
	if includeProperties {
		propsData, err = s.loadExportProperties(c, result)
		if err != nil {
			return EError(c, err)
		}
	}

	f, err := os.CreateTemp("", "export-*.zip")
	if err != nil {
		return EError(c, err)
	}
	defer os.Remove(f.Name())

	z := zip.NewWriter(f)
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(w, flate.BestCompression)
	})

	switch res := result.(type) {
	case dto.IssuesGroupedResponse:
		for i, group := range res.Issues {
			// Группы, отсечённые фильтрами внутри fetchIssuesByGroups, остаются
			// nil-элементами groupMap — без пропуска здесь была nil pointer паника
			if group == nil {
				continue
			}
			fileName := getGroupFileName(group.Entity, i)
			entry, err := z.Create(fileName)
			if err != nil {
				return EError(c, err)
			}
			if err := writeIssuesCSV(entry, group.Issues, propsData); err != nil {
				return EError(c, err)
			}
		}
	case dto.IssuesSearchResponse:
		entry, err := z.Create("issues.csv")
		if err != nil {
			return EError(c, err)
		}
		issues := make([]*dto.IssueWithCount, len(res.Issues))
		for i := range res.Issues {
			issues[i] = &res.Issues[i]
		}
		if err := writeIssuesCSV(entry, issues, propsData); err != nil {
			return EError(c, err)
		}
	}

	if err := z.Close(); err != nil {
		return EError(c, err)
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return EError(c, err)
	}

	c.Response().Header().Set("Content-Disposition", "attachment; filename=issues-export.zip")
	return c.Stream(http.StatusOK, "application/zip", f)
}

// getIssue godoc
// @id getIssue
// @Summary Задачи: получение задачи
// @Description Возвращает информацию о задаче в проекте по её идентификатору или номеру последовательности
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или номеру последовательности задачи"
// @Success 200 {object} dto.Issue "Детали задачи"
// @Failure 204 "Нет контента (пользователь не имеет доступа)"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq} [get]
func (s *Services) getIssue(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	issue := apiContext.GetIssue(apicontext.WithAll())
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	s.hideInvisibleParent(c, issue)
	result := issue.ToDTO()
	permissions, err := s.policy.IssuePermissions(c.Request().Context(), apiContext, issue)
	if err != nil {
		return EError(c, err)
	}
	result.Permissions = permissions.Strings()
	return c.JSON(http.StatusOK, result)
}

// attachmentUpload описывает прикладываемый к задаче файл для проверки
// права: вместе с ним движок получает объём уже приложенного.
func (s *Services) attachmentUpload(db *gorm.DB, issueID uuid.UUID, name, contentType string, size int64) *engine.AttachmentUpload {
	upload := &engine.AttachmentUpload{Name: name, ContentType: contentType, Size: size}
	if err := db.Table("issue_attachments ia").
		Joins("JOIN file_assets fa ON fa.id = ia.asset_id").
		Where("ia.issue_id = ?", issueID).
		Select("coalesce(sum(fa.file_size), 0)").Scan(&upload.IssueTotal).Error; err != nil {
		slog.Error("Issue attachments total size", "issue", issueID, "err", err)
	}
	return upload
}

// visibleComments ограничивает выборку комментариев задачи запроса
// видимыми субъекту.
func (s *Services) visibleComments(c echo.Context, q *gorm.DB) *gorm.DB {
	return s.policy.ScopeComments(c.Request().Context(), apicontext.GetContext(c), q)
}

// visibleCommentEvents убирает из выборки событий активности события о
// комментариях, которые субъект не видит.
func (s *Services) visibleCommentEvents(c echo.Context, q *gorm.DB) *gorm.DB {
	if !s.policy.RestrictsComments() {
		return q
	}
	visible := s.visibleComments(c, s.DB(c).Model(&dao.IssueComment{}).Select("issue_comments.id"))
	return q.Where("(activity_events.field <> ? OR activity_events.new_identifier IN (?))", actField.Comment.Field.String(), visible)
}

// visibleIssues ограничивает выборку задач проекта видимыми субъекту
// запроса: списки внутри карточки (подзадачи, связанные, кандидаты в связи)
// обязаны показывать то же, что и поиск.
func (s *Services) visibleIssues(c echo.Context, q *gorm.DB) *gorm.DB {
	scope := engine.IssueScope{Subject: apicontext.GetContext(c), Kind: engine.ScopeProject}
	return s.policy.ScopeIssues(c.Request().Context(), scope, q)
}

// hideInvisibleParent убирает из карточки сведения о родительской задаче,
// которую субъект не видит; ссылка на родителя остаётся. Проверка нужна
// только при построчной видимости: без неё родитель в том же проекте
// виден всегда.
func (s *Services) hideInvisibleParent(c echo.Context, issue *dao.Issue) {
	if issue.Parent == nil {
		return
	}
	apiContext := apicontext.GetContext(c)
	ctx := c.Request().Context()
	scope := engine.IssueScope{Subject: apiContext, Kind: engine.ScopeProject}
	if !s.policy.RestrictsRows(ctx, scope) {
		return
	}
	if err := s.policy.CanViewIssue(ctx, apiContext, issue.Parent); err != nil {
		issue.Parent = nil
	}
}

// getIssuePermissions godoc
// @id getIssuePermissions
// @Summary Задачи: права текущего пользователя на задачу
// @Description Возвращает разрешённые действия над задачей плоской картой вида {"issue.update": true, "issue.delete": false}. Действия, зависящие от объекта (правка чужого комментария), в карте отсутствуют и решаются при обращении. Ролей наружу не отдаёт.
// @Tags Issues
// @Security ApiKeyAuth
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Success 200 {object} map[string]bool "Разрешённые действия"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 404 {object} apierrors.DefinedError "Задача не найдена"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/permissions [get]
func (s *Services) getIssuePermissions(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	issue := apiContext.GetIssue(apicontext.WithAssignees())
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}
	permissions, err := s.policy.IssuePermissions(c.Request().Context(), apiContext, issue)
	if err != nil {
		return EError(c, err)
	}
	return c.JSON(http.StatusOK, permissions.Strings())
}

// updateIssue godoc
// @id updateIssue
// @Summary Задачи: частичное обновление задачи
// @Description Обновляет указанные поля задачи, такие как состояние, исполнители, наблюдатели, метки и вложения. Вместе со статусом, закрывающим задачу (группы completed и cancelled), принимает запись работ в поле worklog: {"work_date": "2006-01-02", "spent_minutes": 90, "comment": "", "user_id": null}. При обязательном списании в проекте закрыть задачу без неё нельзя
// @Tags Issues
// @Security ApiKeyAuth
// @Accept multipart/form-data
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param issue formData string true "задача в формате JSON"
// @Param files formData file false "Файлы для добавления в задачу"
// @Success 200 {object} dto.Issue "Обновленные данные задачи"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса; для закрытия задачи нужна запись работ; запись работ передана без закрытия"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq} [patch]
func (s *Services) updateIssue(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	project := apiCtx.GetProject()
	projectMember := apiCtx.GetProjectMember()
	issue := apiCtx.GetIssue(apicontext.WithAll())
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}
	user := apiCtx.GetUser()

	oldIssue := *issue
	oldSnapshot := tracker.IssueToSnapshot(*issue)

	var data map[string]interface{}
	form, _ := c.MultipartForm()

	// If comment without attachments
	if form == nil {
		if err := c.Bind(&data); err != nil {
			return EError(c, err)
		}
	} else {
		// else get comment data from "comment" value
		if c.FormValue("issue") == "" {
			//TODO: defined error
			return EError(c, nil)
		}
		if err := json.Unmarshal([]byte(c.FormValue("issue")), &data); err != nil {
			return EError(c, err)
		}

		if !limiter.Limiter.CanAddAttachment(project.WorkspaceId) {
			return EErrorDefined(c, apierrors.ErrAssetsLimitExceed)
		}
	}

	// Без учёта времени оценка не принимается: поле отбрасывается молча, остальная правка идёт.
	if !project.TimeTrackingEnabled {
		delete(data, "estimate_time")
	}

	// Запись работ — не поле задачи: сохраняется отдельной строкой вместе с новым статусом.
	worklogInput, err := worklogs.ParseInput(data["worklog"])
	if err != nil {
		return EError(c, err)
	}

	// Второе написание статуса сводим к первому, чтобы правила перехода
	// проверялись независимо от него.
	if raw, ok := data["state_id"]; ok {
		if _, hasState := data["state"]; !hasState {
			data["state"] = raw
		}
		delete(data, "state_id")
	}

	// Права на отдельные поля. Действие роута разрешает правку задачи вообще,
	// но смена статуса, исполнителей или связей — самостоятельные права:
	// проверяются по составу тела запроса, до применения изменений.
	if err := s.policy.AuthorizeAll(
		c.Request().Context(),
		actionsForIssueFields(data),
		apiCtx,
	); err != nil {
		return EError(c, err)
	}
	delete(data, "worklog")

	if val, ok := data["description_html"]; ok {
		if val == "" {
			delete(data, "description_html")
		} else {
			var locked bool
			if err := s.DB(c).Model(&dao.IssueDescriptionLock{}).
				Select("EXISTS(?)",
					s.DB(c).Model(&dao.IssueDescriptionLock{}).
						Select("1").
						Where("issue_id = ?", issue.ID).
						Where("user_id <> ?", user.ID).
						Where("locked_until > NOW()"),
				).
				Find(&locked).Error; err != nil {
				return EError(c, err)
			}

			if locked {
				return EErrorDefined(c, apierrors.ErrIssueDescriptionLocked)
			}
		}
	}

	var targetDateOk bool
	var targetDate *string
	if val, ok := data["target_date"]; ok {
		if val != nil {
			date, err := utils.FormatDateStr(val.(string), "2006-01-02T15:04:05Z07:00", nil)
			if err != nil {
				return EErrorDefined(c, apierrors.ErrGeneric)
			}

			if d, err := utils.FormatDate(date); err != nil {
				return EErrorDefined(c, apierrors.ErrGeneric)
			} else {
				if time.Now().After(d) {
					return EErrorDefined(c, apierrors.ErrIssueTargetDateExp)
				}
			}
			data["target_date"] = date
			targetDate = &date
		}
		targetDateOk = true
	}

	if name, ok := data["name"]; ok {
		if len(strings.TrimSpace(name.(string))) == 0 {
			return EErrorDefined(c, apierrors.ErrIssueNameEmpty)
		}
	}

	// Оценка: null очищает, число — минуты. Поле вне запроса оценку не трогает.
	if raw, ok := data["estimate_time"]; ok {
		estimate, valid := dao.IssueEstimateTimeFromJSON(raw)
		if !valid {
			return EErrorDefined(c, apierrors.ErrIssueEstimateTime)
		}
		if estimate == nil {
			data["estimate_time"] = nil
		} else {
			data["estimate_time"] = *estimate
		}
	}

	var unpinTask bool
	if parentId, ok := data["parent"]; ok {
		if parentId != nil {
			parentUUID, err := uuid.FromString(parentId.(string))
			if err != nil {
				return EError(c, err)
			}

			if !(oldIssue.ParentId.Valid && oldIssue.ParentId.UUID == parentUUID) {
				var ancestorIDs []uuid.UUID
				err = s.DB(c).Raw(`
                WITH RECURSIVE ancestor_chain AS (
                    SELECT id, parent_id FROM issues WHERE id = ?
                    UNION ALL
                    SELECT i.id, i.parent_id FROM issues i
                    JOIN ancestor_chain ac ON i.id = ac.parent_id
                )
                SELECT id FROM ancestor_chain WHERE id != ?;
            `, parentUUID, parentUUID).Scan(&ancestorIDs).Error

				if err != nil {
					return EError(c, err)
				}

				if slices.Contains(ancestorIDs, issue.ID) {
					return EErrorDefined(c, apierrors.ErrChildDependency)
				}
			}

			data["parent"] = parentUUID
		} else {
			if issue.Parent != nil {
				unpinTask = issue.Parent.CreatedById == user.ID && len(data) == 4
			}
		}
		data["parent_id"] = parentId
	}
	// Тип задачи: клиент присылает issue_type, в базе колонка issue_type_id.
	// null сбрасывает тип. Второе написание ключа сводим к первому, чтобы
	// проверка принадлежности типа проекту была одна
	if raw, ok := data["issue_type_id"]; ok {
		if _, hasAlias := data["issue_type"]; !hasAlias {
			data["issue_type"] = raw
		}
		delete(data, "issue_type_id")
	}
	if issueTypeId, ok := data["issue_type"]; ok {
		if issueTypeId == nil {
			data["issue_type_id"] = uuid.NullUUID{}
		} else {
			str, ok := issueTypeId.(string)
			if !ok {
				return EErrorDefined(c, apierrors.ErrIssueTypeNotFound)
			}
			issueTypeUUID, err := uuid.FromString(str)
			if err != nil {
				return EErrorDefined(c, apierrors.ErrIssueTypeNotFound)
			}

			var exists bool
			if err := s.DB(c).Model(&dao.IssueType{}).
				Select("count(*) > 0").
				Where("id = ?", issueTypeUUID).
				Where("project_id = ?", issue.ProjectId).
				Find(&exists).Error; err != nil {
				return EError(c, err)
			}
			if !exists {
				return EErrorDefined(c, apierrors.ErrIssueTypeNotFound)
			}

			data["issue_type_id"] = uuid.NullUUID{UUID: issueTypeUUID, Valid: true}
		}
	}

	updateAll := projectMember.Role == types.AdminRole || issue.CreatedById == user.ID || unpinTask
	// Остальным дату начала двигает только смена статуса ниже, не ручная правка.
	if !updateAll {
		delete(data, "start_date")
	}

	// State change
	var statusChange bool
	var newState dao.State
	if stateId, ok := data["state"]; ok {
		statusChange = true
		stateIdStr, ok := stateId.(string)
		if !ok {
			return EErrorDefined(c, apierrors.ErrProjectStateNotFound)
		}
		stateUUID, err := uuid.FromString(stateIdStr)
		if err != nil {
			return EError(c, err)
		}

		data["state_id"] = stateUUID

		if err := s.DB(c).Where("id = ?", stateUUID).
			Where("project_id = ?", issue.ProjectId).
			First(&newState).Error; err != nil {
			return EError(c, err)
		}

		issue.State = &newState
		issue.StateId = newState.ID
	}

	// Списание времени при закрытии задачи.
	isClosing := newState.IsClosed() && !oldIssue.State.IsClosed()
	worklog, err := worklogs.ForIssueUpdate(c.Request().Context(), s.policy, apiCtx, worklogInput, isClosing)
	if err != nil {
		return EError(c, err)
	}

	if statusChange {
		// Сначала хуки движка, затем допустимость перехода — прежний порядок.
		transition := engine.StateTransition{Subject: apiCtx, Issue: &oldIssue, To: newState}
		if err := s.policy.BeforeStateChange(c.Request().Context(), transition); err != nil {
			return EError(c, err)
		}
		if err := s.policy.CheckTransition(c.Request().Context(), transition); err != nil {
			return EError(c, err)
		}

		now := &types.TargetDateTimeZ{Time: time.Now()}
		wasStarted := oldIssue.State != nil && oldIssue.State.Group == "started"
		switch newState.Group {
		case "started":
			if !wasStarted {
				data["start_date"] = now
			}
		case "backlog", "unstarted":
			if wasStarted {
				data["start_date"] = nil
			}
		}

		if !newState.IsClosed() {
			data["completed_at"] = nil
		} else if isClosing || oldIssue.CompletedAt == nil {
			// У отменённых раньше задач даты нет: ставим при переводе в другой закрытый статус.
			data["completed_at"] = now
		}
	}

	prepareUUIDParams := func(in []interface{}) []interface{} {
		var res []interface{}
		for _, i2 := range in {
			if id := uuid.FromStringOrNil(i2.(string)); !id.IsNil() {
				res = append(res, id)
			}
		}
		return utils.SetToSlice(utils.SliceToSet(res))
	}

	blockers, blockersOk := data["blockers_list"].([]interface{}) // задача блокирует [blocker_issues]
	if blockersOk {
		blockers = prepareUUIDParams(blockers)
		data["blockers_list"] = blockers
	}
	assignees, assigneesOk := data["assignees_list"].([]interface{})
	if assigneesOk {
		assignees = prepareUUIDParams(assignees)
		data["assignees_list"] = assignees
	}
	watchers, watchersOk := data["watchers_list"].([]interface{})
	if watchersOk {
		watchers = prepareUUIDParams(watchers)
		data["watchers_list"] = watchers
	}
	labels, labelsOk := data["labels_list"].([]interface{})
	if labelsOk {
		labels = prepareUUIDParams(labels)
		data["labels_list"] = labels
	}
	blocks, blocksOk := data["blocks_list"].([]interface{}) // блокируют эту задачу [blocked_issues]
	if blocksOk {
		blocks = prepareUUIDParams(blocks)
		data["blocks_list"] = blocks
	}
	parent, parentOk := data["parent"]

	//var getProjectMemberList []dao.ProjectMember
	var allProjectMembers []dao.User
	var allProjectLabels []dao.Label
	if watchersOk || assigneesOk {
		if err := s.DB(c).
			Where("id in (?)", s.DB(c).Model(&dao.ProjectMember{}).
				Select("member_id").
				Where("project_id = ?", project.ID)).
			Find(&allProjectMembers).Error; err != nil {
			return EError(c, err)
		}
	}

	if labelsOk {
		if err := s.DB(c).Where("project_id = ?", project.ID).Find(&allProjectLabels).Error; err != nil {
			return EError(c, err)
		}
	}

	// Reset sort order
	if parentOk && parent == nil {
		data["sort_order"] = 0
	} else if parentOk && parent != nil {
		var sortOrder int
		if err := s.DB(c).Select("coalesce(max(sort_order), 0)").Model(&dao.Issue{}).Where("parent_id = ?", parent).Find(&sortOrder).Error; err != nil {
			return EError(c, err)
		}
		data["sort_order"] = sortOrder + 1
	}

	// Хуки движка на смену исполнителей, наблюдателей и меток
	{
		ctx := c.Request().Context()
		if assigneesOk {
			assigneesUser := dao.GetUserFromProjectMember(allProjectMembers, assignees)
			if err := s.policy.BeforeAssigneesChange(ctx, apiCtx, oldIssue, assigneesUser); err != nil {
				return EError(c, err)
			}
		}

		if watchersOk {
			watchersUser := dao.GetUserFromProjectMember(allProjectMembers, watchers)
			if err := s.policy.BeforeWatchersChange(ctx, apiCtx, oldIssue, watchersUser); err != nil {
				return EError(c, err)
			}
		}

		if labelsOk {
			var currentLabels []dao.Label
			for _, daoLabel := range allProjectLabels {
				for _, label := range labels {
					if daoLabel.ID == label {
						currentLabels = append(currentLabels, daoLabel)
					}
				}
			}
			if err := s.policy.BeforeLabelsChange(ctx, apiCtx, oldIssue, currentLabels); err != nil {
				return EError(c, err)
			}
		}
	}

	// Исполнителю задачи доступны связи: родитель и блокировки.
	// Гостю-исполнителю - нет: гость по чужим задачам read-only (мидлварь его сюда
	// и так не пустит, проверка роли - страховка на случай смены правил мидлвари)
	canManageRelations := updateAll ||
		(projectMember.Role >= types.MemberRole && issue.IsAssignee(user.ID))

	userID := uuid.NullUUID{UUID: user.ID, Valid: true}
	if err := s.DB(c).Transaction(func(tx *gorm.DB) error {
		// Upload new files
		if form != nil {
			// Save issue attachments to
			for _, f := range form.File["files"] {
				fileAsset := dao.FileAsset{
					Id:          dao.GenUUID(),
					CreatedAt:   time.Now(),
					CreatedById: userID,
					Name:        f.Filename,
					FileSize:    int(f.Size),
					WorkspaceId: uuid.NullUUID{UUID: issue.WorkspaceId, Valid: true},
					IssueId:     uuid.NullUUID{Valid: true, UUID: issue.ID},
				}

				if err := s.uploadAssetForm(tx, f, &fileAsset,
					filestorage.Metadata{
						WorkspaceId: issue.WorkspaceId.String(),
						ProjectId:   issue.ProjectId.String(),
						IssueId:     issue.ID.String(),
					}); err != nil {
					return err
				}

				issue.InlineAttachments = append(issue.InlineAttachments, fileAsset)
			}
		}

		dataField := utils.MapToSlice(data, func(k string, v interface{}) string { return actField.ReqFieldMapping(k) })
		if hasRecentFieldUpdate(tx.Where("issue_id = ?", issue.ID), user.ID, dataField...) {
			return apierrors.ErrUpdateTooFrequent
		}

		// Update blockers
		if blockersOk && canManageRelations {
			// Delete all blockers
			if err := tx.Where("block_id = ?", issue.ID).Unscoped().Delete(&dao.IssueBlocker{}).Error; err != nil {
				return err
			}

			var newBlockers []dao.IssueBlocker
			for _, blocker := range blockers {
				blockerUUID, err := uuid.FromString(fmt.Sprint(blocker))
				if err != nil {
					return err
				}
				newBlockers = append(newBlockers, dao.IssueBlocker{
					Id:          dao.GenUUID(),
					BlockedById: blockerUUID,
					BlockId:     issue.ID,
					ProjectId:   issue.ProjectId,
					WorkspaceId: issue.WorkspaceId,
					CreatedById: userID,
					UpdatedById: userID,
				})
			}
			if err := tx.CreateInBatches(&newBlockers, 10).Error; err != nil {
				return err
			}
		}

		// Update assignees
		if assigneesOk {

			// Delete all assignees
			if err := tx.Where("issue_id = ?", issue.ID).Unscoped().Delete(&dao.IssueAssignee{}).Error; err != nil {
				return err
			}

			var newAssignees []dao.IssueAssignee
			for _, assignee := range assignees {
				assigneeUUID := uuid.FromStringOrNil(fmt.Sprint(assignee))
				newAssignees = append(newAssignees, dao.IssueAssignee{
					Id:          dao.GenUUID(),
					AssigneeId:  assigneeUUID,
					IssueId:     issue.ID,
					ProjectId:   issue.ProjectId,
					WorkspaceId: issue.WorkspaceId,
					CreatedById: userID,
					UpdatedById: userID,
				})
			}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&newAssignees, 10).Error; err != nil {
				return err
			}
		}

		// Update watchers
		if watchersOk {
			// Delete all watchers
			if err := tx.Where("issue_id = ?", issue.ID).Unscoped().Delete(&dao.IssueWatcher{}).Error; err != nil {
				return err
			}

			var newWatchers []dao.IssueWatcher
			for _, watcher := range watchers {
				watcherUUID := uuid.FromStringOrNil(fmt.Sprint(watcher))
				newWatchers = append(newWatchers, dao.IssueWatcher{
					Id:          dao.GenUUID(),
					WatcherId:   watcherUUID,
					IssueId:     issue.ID,
					ProjectId:   issue.ProjectId,
					WorkspaceId: issue.WorkspaceId,
					CreatedById: userID,
					UpdatedById: userID,
				})
			}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&newWatchers, 10).Error; err != nil {
				return err
			}
		}

		// Update labels
		if labelsOk {
			// Delete all labels
			if err := tx.Where("issue_id = ?", issue.ID).Unscoped().Delete(&dao.IssueLabel{}).Error; err != nil {
				return err
			}

			var newLabels []dao.IssueLabel
			for _, label := range labels {
				newLabels = append(newLabels, dao.IssueLabel{
					Id:          dao.GenUUID(),
					LabelId:     uuid.Must(uuid.FromString(fmt.Sprint(label))),
					IssueId:     issue.ID,
					ProjectId:   issue.ProjectId,
					WorkspaceId: issue.WorkspaceId,
					CreatedById: userID,
					UpdatedById: userID,
				})
			}
			if err := tx.CreateInBatches(&newLabels, 10).Error; err != nil {
				return err
			}
		}

		// Update blocked
		if blocksOk && canManageRelations {
			// Delete all blocked
			if err := tx.Where("blocked_by_id = ?", issue.ID).Unscoped().Delete(&dao.IssueBlocker{}).Error; err != nil {
				return err
			}

			var newBlocked []dao.IssueBlocker
			for _, block := range blocks {
				blockUUID, err := uuid.FromString(fmt.Sprint(block))
				if err != nil {
					return err
				}
				newBlocked = append(newBlocked, dao.IssueBlocker{
					Id:          dao.GenUUID(),
					BlockId:     blockUUID,
					BlockedById: issue.ID,
					ProjectId:   issue.ProjectId,
					WorkspaceId: issue.WorkspaceId,
					CreatedById: userID,
					UpdatedById: userID,
				})
			}
			if err := tx.CreateInBatches(&newBlocked, 10).Error; err != nil {
				return err
			}
		}

		if targetDateOk || issue.TargetDate != nil {
			if targetDateOk || assigneesOk || watchersOk {
				assigneeIds := &issue.AssigneeIDs
				watcherIds := &issue.WatcherIDs
				var notifyUserIds []uuid.UUID

				if targetDateOk {
					notifyUserIds = issue.AssigneeIDs
					notifyUserIds = append(notifyUserIds, issue.WatcherIDs...)
				}

				if assigneesOk || watchersOk {
					dateStr, err := notifications.FormatDate(issue.TargetDate.Time.String(), "2006-01-02", nil)
					if err != nil {
						return EErrorDefined(c, apierrors.ErrGeneric)
					}

					if assigneesOk {
						notifyUserIds = []uuid.UUID{}
						for _, v := range assignees {
							if str, ok := v.(uuid.UUID); ok {
								notifyUserIds = append(notifyUserIds, str)
							}
						}
						notifyUserIds = append(notifyUserIds, *watcherIds...)
					}
					if watchersOk {
						notifyUserIds = []uuid.UUID{}

						for _, v := range watchers {
							if str, ok := v.(uuid.UUID); ok {
								notifyUserIds = append(notifyUserIds, str)
							}
						}
						notifyUserIds = append(notifyUserIds, *assigneeIds...)
					}

					targetDate = &dateStr
				}
				notifyUserIds = append(notifyUserIds, issue.Author.ID)

				err := notifications.CreateDeadlineNotification(tx, issue, targetDate, notifyUserIds)
				if err != nil {
					return err
				}
			}

		}

		issue.UpdatedAt = time.Now()
		issue.UpdatedById = uuid.NullUUID{UUID: user.ID, Valid: true}

		data["updated_at"] = time.Now()
		data["updated_by_id"] = userID

		var err error
		if updateAll {
			err = tx.Model(issue).Select(issue.FieldsAllowedForUpdate()).Updates(data).Error
		} else if canManageRelations {
			err = tx.Model(issue).Select(issue.FieldsAllowedForRelationsUpdate()).Updates(data).Error
		} else {
			err = tx.Model(issue).Select(issue.FieldsAllowedForAllUpdate()).Updates(data).Error
		}
		if err != nil {
			return err
		}

		if worklog != nil {
			if err := tx.Create(worklog).Error; err != nil {
				return err
			}
		}

		if err = tx.Where("issue_id = ?", issue.ID).Delete(&dao.IssueDescriptionLock{}).Error; err != nil && err != gorm.ErrRecordNotFound {
			return err
		}

		return nil
	}); err != nil {
		if err.Error() == "forbidden" {
			return EErrorDefined(c, apierrors.ErrIssueUpdateForbidden)
		}
		return EError(c, err)
	}

	updatedIssue := apiCtx.CleanIssue().GetIssue(apicontext.WithAll())

	newSnapshot := tracker.IssueToSnapshot(*updatedIssue)

	if err := s.snapshotTracker.TrackChanges(types.LayerIssue, oldSnapshot, newSnapshot, issue, user); err != nil {
		return EError(c, err)
	}
	if worklog != nil {
		s.trackWorklog(c, issue, user, nil, tracker.WorklogToSnapshot(worklog))
	}
	if statusChange {
		// Изменение уже сохранено: after-хук его не отменяет, отказ — только в лог.
		if err := s.policy.AfterStateChange(c.Request().Context(), engine.StateTransition{
			Subject: apiCtx, Issue: &oldIssue, To: newState,
		}); err != nil {
			slog.ErrorContext(c.Request().Context(), "After state change hook", "err", err)
		}
	}

	return c.JSON(http.StatusOK, updatedIssue.ToDTO())
}

// deleteIssue godoc
// @id deleteIssue
// @Summary Задачи: удаление задачи
// @Description Удаляет задачу из проекта. Только автор задачи или администратор могут выполнить удаление.
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Success 200 "Задача успешно удалена"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq} [delete]
func (s *Services) deleteIssue(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	project := apiContext.GetProject()
	issue := apiContext.GetIssue(apicontext.WithAll())
	if apiContext.Error() != nil || issue == nil {
		return EError(c, apiContext.Error())
	}
	user := apiContext.GetUser()

	// Право на удаление зависит от самой задачи и настроек проекта,
	// поэтому проверяется с объектом действия.
	if err := s.policy.Authorize(
		c.Request().Context(),
		engine.ActionIssueDelete,
		apiContext,
		policy.On(issue),
	); err != nil {
		return EErrorDefined(c, apierrors.ErrDeleteIssueForbidden)
	}
	oldSnapshot := tracker.IssueToSnapshot(*issue)

	if err := s.DB(c).Delete(&issue).Error; err != nil {
		if err.Error() == "forbidden" {
			return EErrorDefined(c, apierrors.ErrDocUpdateForbidden)
		}
		return EError(c, err)
	}

	if err := s.snapshotTracker.TrackChanges(types.LayerProject, oldSnapshot, nil, project, user); err != nil {
		errStack.GetError(c, err)
	}

	return c.NoContent(http.StatusOK)
}

// getAvailableStates godoc
// @id getAvailableStates
// @Summary Задачи: получение доступных статусов
// @Description Возвращает список статусов, в которые можно перевести текущую задачу. Для администраторов возвращаются все статусы проекта, для остальных пользователей — только те статусы, которые разрешены правилами перехода из текущего статуса задачи.
// @Tags Issues StatesFlow
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Success 200 {array} dto.StateLight "Словарь доступных статусов, где ключ — ID статуса"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/available-states [get]
func (s *Services) getAvailableStates(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	projectMember := apiContext.GetProjectMember()
	issue := apiContext.GetIssue()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	// Список доступных статусов сужает тот же движок, что проверяет переход:
	// показанный статус обязан приниматься при сохранении.
	query := s.policy.ScopeStates(
		c.Request().Context(),
		engine.StateScopeRequest{
			Subject:   apiContext,
			ProjectID: projectMember.ProjectId,
			Issue:     issue,
		},
		s.DB(c).Where("project_id = ?", projectMember.ProjectId).Order("sequence"),
	)

	var states []dao.State
	if err := query.Find(&states).Error; err != nil {
		return EError(c, err)
	}

	return c.JSON(http.StatusOK, utils.SliceToSlice(&states, func(v *dao.State) dto.StateLight { return *v.ToLightDTO() }))
}

// ############# Sub-issues methods ###################

// getSubIssueList godoc
// @id getSubIssueList
// @Summary Задачи: получение списка подзадач
// @Description Возвращает список подзадач для указанной задачи с распределением по состояниям
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Success 200 {object} dto.ResponseSubIssueList "Список подзадач и распределение состояний"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/sub-issues [get]
func (s *Services) getSubIssueList(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	project := apiContext.GetProject()
	issue := apiContext.GetIssue()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}
	issueId := issue.ID

	manualSort := false

	if err := echo.QueryParamsBinder(c).Bool("manual_sort", &manualSort).BindError(); err != nil {
		return EError(c, err)
	}

	query := s.visibleIssues(c, s.DB(c)).
		Where(&dao.Issue{ParentId: uuid.NullUUID{UUID: issueId, Valid: true}, ProjectId: project.ID}).
		Joins("State").
		Joins("Project").
		Joins("Workspace").
		Joins("Author")

	if !manualSort {
		query = query.Order(`"State".sequence, sequence_id`)
		//Select(`issues.*, case "State".group when 'backlog' then 1 when 'unstarted' then 2 when 'started' then 3 when 'completed' then 4 when 'cancelled' then 5 end as state_sort`).
		//Order("state_sort, sequence_id")
	} else {
		query = query.Order("sort_order, sequence_id")
	}

	var subIssues []dao.Issue
	if err := query.
		Find(&subIssues).Error; err != nil {
		return EError(c, err)
	}

	stateDistribution := make(map[string]int)
	for _, issue := range subIssues {
		if _, ok := stateDistribution[issue.State.Group]; !ok {
			stateDistribution[issue.State.Group] = 0
		}
		stateDistribution[issue.State.Group] = stateDistribution[issue.State.Group] + 1
	}

	resp := dto.ResponseSubIssueList{
		SubIssues:         utils.SliceToSlice(&subIssues, func(i *dao.Issue) dto.Issue { return *i.ToDTO() }),
		StateDistribution: stateDistribution,
	}
	return c.JSON(http.StatusOK, resp)
}

// addSubIssueList godoc
// @id addSubIssueList
// @Summary Задачи: добавление подзадач
// @Description Добавляет указанные задачи как подзадачи для текущей задачи
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param data body SubIssuesIds true "Идентификаторы подзадач для добавления"
// @Success 200 {array} dto.IssueLight "Список добавленных подзадач"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/sub-issues [post]
func (s *Services) addSubIssueList(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	project := apiContext.GetProject()
	projectMember := apiContext.GetProjectMember()
	parentIssue := apiContext.GetIssue()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}
	user := apiContext.GetUser()

	var req SubIssuesIds
	if err := c.Bind(&req); err != nil {
		return EError(c, err)
	}

	if len(req.SubIssueIDs) == 0 {
		return c.JSON(http.StatusOK, []dao.Issue{})
	}

	var subIssueIDs []string
	for _, id := range req.SubIssueIDs {
		rootId, err := s.getRootAncestorID(s.db, id)
		if err != nil {
			return EError(c, err)
		}
		if rootId != parentIssue.ID.String() {
			subIssueIDs = append(subIssueIDs, id.String())
		}
	}

	query := s.DB(c).
		Preload("Project").
		Preload("Assignees").
		Where("project_id = ?", project.ID).
		Where("parent_id is null").
		Where("id in ?", subIssueIDs)

	if projectMember.Role < types.AdminRole {
		query = query.Where(dao.Issue{}.RelationCandidates(s.db, user.ID, projectMember.Role))
	}

	var subIssues []dao.Issue
	if err := query.
		Find(&subIssues).Error; err != nil {
		return EError(c, err)
	}

	var maxSortOrder int
	if err := s.DB(c).Select("coalesce(max(sort_order), 0)").Where("parent_id = ?", parentIssue.ID).Model(&dao.Issue{}).Find(&maxSortOrder).Error; err != nil {
		return EError(c, err)
	}

	// Save old data for activity tracking
	oldSubIssuesData := make([]tracker.IssueSnapshot, len(subIssues))
	for i, issue := range subIssues {
		oldSubIssuesData[i] = tracker.IssueToSnapshot(issue)
	}

	id, err := uuid.FromString(parentIssue.ID.String())
	if err != nil {
		return EError(c, err)
	}
	parentId := uuid.NullUUID{UUID: id, Valid: true}

	for i := range subIssues {
		if projectMember.Role != types.AdminRole && subIssues[i].CreatedById != user.ID &&
			!(projectMember.Role >= types.MemberRole && subIssues[i].IsAssignee(user.ID)) {
			return EErrorDefined(c, apierrors.ErrPermissionParentIssue)
		}
		subIssues[i].ParentId = parentId
		subIssues[i].UpdatedById = uuid.NullUUID{UUID: user.ID, Valid: true}
		subIssues[i].SortOrder = i + maxSortOrder + 1
	}

	// Omit(clause.Associations) обязателен: Assignees загружены Preload'ом для
	// проверки IsAssignee, а автосохранение many2many пишет в issue_assignees
	// без id (join-таблица не через SetupJoinTable) и валит запрос
	if err := s.DB(c).Omit(clause.Associations).Save(&subIssues).Error; err != nil {
		return EError(c, err)
	}

	// Save new data for activity tracking
	//newSubIssuesData := make([]map[string]interface{}, len(subIssues))
	//for i := range subIssues {
	//	newSubIssuesData[i] = make(map[string]interface{})
	//	newSubIssuesData[i]["parent"] = parentId.UUID
	//}

	//// Activity tracking
	for i, subIssue := range subIssues {
		subIssue.Parent = parentIssue
		newSnapshot := tracker.IssueToSnapshot(subIssue)

		if err := s.snapshotTracker.TrackChanges(types.LayerIssue, oldSubIssuesData[i], newSnapshot, subIssue, user); err != nil {
			errStack.GetError(c, err)
		}
	}

	return c.JSON(http.StatusOK, utils.SliceToSlice(&subIssues, func(i *dao.Issue) dto.IssueLight { return *i.ToLightDTO() }))
}

// moveSubIssueUp godoc
// @id moveSubIssueUp
// @Summary Задачи: перемещение подзадачи вверх в списке
// @Description Перемещает подзадачу выше по списку при ручной сортировке детей
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path int true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param subIssueId path string true "Идентификатор подзадачи"
// @Success 200 "Подзадача успешно перемещена"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/sub-issues/{subIssueId}/up [post]
func (s *Services) moveSubIssueUp(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	project := apiContext.GetProject()
	parentIssue := apiContext.GetIssue()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	subIssueId := c.Param("subIssueId")

	if err := s.DB(c).Transaction(func(tx *gorm.DB) error {
		var subIssue dao.Issue
		if err := tx.Model(&subIssue).
			Clauses(clause.Returning{Columns: []clause.Column{{Name: "sort_order"}}}).
			Where("id = ?", subIssueId).
			Where("workspace_id = ?", project.WorkspaceId).
			Where("project_id = ?", project.ID).
			Where("parent_id = ?", parentIssue.ID).
			Update("sort_order", gorm.Expr("GREATEST(sort_order - 1, 0)")).Error; err != nil {
			return err
		}

		return tx.
			Model(&dao.Issue{}).
			Where("workspace_id = ?", project.WorkspaceId).
			Where("project_id = ?", project.ID).
			Where("parent_id = ?", parentIssue.ID).
			Where("sort_order = ?", subIssue.SortOrder).
			Where("id != ?", subIssueId).
			Update("sort_order", subIssue.SortOrder+1).Error
	}); err != nil {
		if err == gorm.ErrRecordNotFound {
			return EErrorDefined(c, apierrors.ErrIssueNotFound)
		}
		return EError(c, err)
	}

	return c.NoContent(http.StatusOK)
}

// moveSubIssueDown godoc
// @id moveSubIssueDown
// @Summary Задачи: перемещение подзадачи вверх в списке
// @Description Перемещает подзадачу выше по списку при ручной сортировке детей
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path int true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param subIssueId path string true "Идентификатор подзадачи"
// @Success 200 "Подзадача успешно перемещена"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/sub-issues/{subIssueId}/down [post]
func (s *Services) moveSubIssueDown(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	project := apiContext.GetProject()
	parentIssue := apiContext.GetIssue()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	subIssueId := c.Param("subIssueId")

	if err := s.DB(c).Transaction(func(tx *gorm.DB) error {
		var subIssue dao.Issue
		if err := tx.Model(&subIssue).
			Clauses(clause.Returning{Columns: []clause.Column{{Name: "sort_order"}}}).
			Where("id = ?", subIssueId).
			Where("workspace_id = ?", project.WorkspaceId).
			Where("project_id = ?", project.ID).
			Where("parent_id = ?", parentIssue.ID).
			Update("sort_order",
				gorm.Expr("LEAST(sort_order + 1, (?))",
					s.DB(c).Select("max(sort_order) + 1").
						Where("workspace_id = ?", project.WorkspaceId).
						Where("project_id = ?", project.ID).
						Where("parent_id = ?", parentIssue.ID).
						Where("id != ?", subIssueId).
						Model(&dao.Issue{}),
				)).Error; err != nil {
			return err
		}

		return tx.
			Model(&dao.Issue{}).
			Where("workspace_id = ?", project.WorkspaceId).
			Where("project_id = ?", project.ID).
			Where("parent_id = ?", parentIssue.ID).
			Where("sort_order = ?", subIssue.SortOrder).
			Where("id != ?", subIssueId).
			Update("sort_order", subIssue.SortOrder-1).Error
	}); err != nil {
		if err == gorm.ErrRecordNotFound {
			return EErrorDefined(c, apierrors.ErrIssueNotFound)
		}
		return EError(c, err)
	}

	return c.NoContent(http.StatusOK)
}

// ############# Search for available issues methods ###################

// getAvailableSubIssueList godoc
// @id getAvailableSubIssueList
// @Summary Задачи: поиск доступных подзадач
// @Description Поиск задач, доступных для добавления в качестве подзадач
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param offset query int false "Смещение для пагинации"
// @Param limit query int false "Лимит записей"
// @Param order_by query string false "Поле для сортировки"
// @Param desc query bool false "Сортировка по убыванию"
// @Param search_query query string false "Поисковый запрос"
// @Success 200 {object} dao.PaginationResponse{result=[]dto.Issue} "Список доступных задач для добавления"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/sub-issues/available [get]
func (s *Services) getAvailableSubIssueList(c echo.Context) error {
	return s.availableIssues(c, SearchSubIssues)
}

// getAvailableParentIssueList godoc
// @id getAvailableParentIssueList
// @Summary Задачи: поиск доступных родительских задач
// @Description Поиск задач, доступных для назначения в качестве родительских для текущей задачи
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param offset query int false "Смещение для пагинации"
// @Param limit query int false "Лимит записей"
// @Param order_by query string false "Поле для сортировки"
// @Param desc query bool false "Сортировка по убыванию"
// @Param search_query query string false "Поисковый запрос"
// @Success 200 {object} dao.PaginationResponse{result=[]dto.Issue} "Список доступных родительских задач"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/parent-issues/available [get]
func (s *Services) getAvailableParentIssueList(c echo.Context) error {
	return s.availableIssues(c, SearchParentIssues)
}

// getAvailableBlocksIssueList godoc
// @id getAvailableBlocksIssueList
// @Summary Задачи: поиск доступных блокируемых задач
// @Description Поиск задач, которые могут быть добавлены в качестве блокируемых текущей задачей
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param offset query int false "Смещение для пагинации"
// @Param limit query int false "Лимит записей"
// @Param order_by query string false "Поле для сортировки"
// @Param desc query bool false "Сортировка по убыванию"
// @Param search_query query string false "Поисковый запрос"
// @Success 200 {object} dao.PaginationResponse{result=[]dto.Issue} "Список доступных блокируемых задач"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/blocks-issues/available [get]
func (s *Services) getAvailableBlocksIssueList(c echo.Context) error {
	return s.availableIssues(c, SearchBlocksIssues)
}

// getAvailableBlockersIssueList godoc
// @id getAvailableBlockersIssueList
// @Summary Задачи: поиск доступных блокирующих задач
// @Description Поиск задач, которые могут быть добавлены в качестве блокирующих для текущей задачи
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param offset query int false "Смещение для пагинации"
// @Param limit query int false "Лимит записей"
// @Param order_by query string false "Поле для сортировки"
// @Param desc query bool false "Сортировка по убыванию"
// @Param search_query query string false "Поисковый запрос"
// @Success 200 {object} dao.PaginationResponse{result=[]dto.Issue}"Список доступных блокирующих задач"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/blockers-issues/available [get]
func (s *Services) getAvailableBlockersIssueList(c echo.Context) error {
	return s.availableIssues(c, SearchBlockersIssues)
}

// getAvailableLinkedIssueList godoc
// @id getAvailableLinkedIssueList
// @Summary Задачи: поиск доступных для связывания задач
// @Description Поиск задач, которые могут быть связаны с текущей задачи
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param offset query int false "Смещение для пагинации"
// @Param limit query int false "Лимит записей"
// @Param order_by query string false "Поле для сортировки"
// @Param desc query bool false "Сортировка по убыванию"
// @Param search_query query string false "Поисковый запрос"
// @Success 200 {object} dao.PaginationResponse{result=[]dto.Issue} "Список доступных блокирующих задач"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/linked-issues/available/ [get]
func (s *Services) getAvailableLinkedIssueList(c echo.Context) error {
	return s.availableIssues(c, SearchLinkedIssues)
}

const (
	SearchParentIssues = iota
	SearchSubIssues
	SearchBlocksIssues
	SearchBlockersIssues
	SearchLinkedIssues
)

func (s *Services) availableIssues(c echo.Context, issuesType int) error {
	apiContext := apicontext.GetContext(c)
	member := apiContext.GetProjectMember()
	currentIssue := apiContext.GetIssue(apicontext.WithAuthor(), apicontext.WithAssignees())
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	offset := 0
	limit := 100
	orderBy := "name"

	desc := false
	searchQuery := ""

	if err := echo.QueryParamsBinder(c).
		Int("offset", &offset).
		Int("limit", &limit).
		String("order_by", &orderBy).
		Bool("desc", &desc).
		String("search_query", &searchQuery).
		BindError(); err != nil {
		return EError(c, err)
	}

	if limit > 100 {
		limit = 100
	}

	query := s.visibleIssues(c, s.DB(c)).
		Preload("Workspace").
		Preload("Watchers").
		Preload("Assignees").
		Preload("Author").
		Joins("join projects p on p.id = issues.project_id").
		Where("issues.id != ?", currentIssue.ID).
		Where("project_id = ?", currentIssue.ProjectId).
		Order(clause.OrderByColumn{
			Column: clause.Column{Name: orderBy},
			Desc:   desc,
		})

	if member.Role < types.AdminRole && (issuesType == SearchParentIssues || issuesType == SearchSubIssues) {
		query = query.Where(dao.Issue{}.RelationCandidates(s.db, member.MemberId, member.Role))
	}

	switch issuesType {
	case SearchParentIssues:
		familyIDs, err := s.getDescendantIssueIDs(s.db, currentIssue.ID)
		if err != nil {
			return EError(c, err)
		}
		if len(familyIDs) > 0 {
			query = query.Where("issues.id NOT IN (?)", familyIDs)
		}
		if currentIssue.ParentId.Valid {
			query = query.Where("issues.id != ?", currentIssue.ParentId)
		}
	case SearchSubIssues:
		query = query.Where("parent_id is null")
		if currentIssue.ParentId.Valid {
			rootId, err := s.getRootAncestorID(s.db, currentIssue.ID)
			if err != nil {
				return EError(c, err)
			}
			query = query.Where("issues.id != ?", rootId)
		}
	case SearchBlocksIssues:
		blockedIssueIDs, err := s.getBlockedIssueIDs(s.db, currentIssue.ID)
		if err != nil {
			return EError(c, fmt.Errorf("error in recursive query for blocked issues: %v", err))
		}
		if len(blockedIssueIDs) > 0 {
			query = query.Where("issues.id NOT IN (?)", blockedIssueIDs)
		}
		query = query.Where("issues.id NOT IN (?)",
			s.DB(c).
				Select("block_id").
				Where("blocked_by_id = ?", currentIssue.ID).
				Where("project_id = ?", currentIssue.ProjectId).
				Model(&dao.IssueBlocker{}),
		)
	case SearchBlockersIssues:
		blockingIssueIDs, err := s.getBlockingIssueIDs(s.db, currentIssue.ID)
		if err != nil {
			return EError(c, fmt.Errorf("error in recursive query for blockers: %v", err))
		}
		if len(blockingIssueIDs) > 0 {
			query = query.Where("issues.id NOT IN (?)", blockingIssueIDs)
		}
		query = query.Where("issues.id NOT IN (?)",
			s.DB(c).
				Select("blocked_by_id").
				Where("block_id = ?", currentIssue.ID).
				Where("project_id = ?", currentIssue.ProjectId).
				Model(&dao.IssueBlocker{}),
		)
	case SearchLinkedIssues:
		if member.Role == types.GuestRole ||
			(member.Role == types.MemberRole &&
				currentIssue.Author.ID != apiContext.GetUser().ID &&
				!currentIssue.IsAssignee(apiContext.GetUser().ID)) {
			query = query.Where("1 = 0")
		}
	default:
		return EError(c, fmt.Errorf("unsupported available issues search type %d", issuesType))
	}

	if searchQuery != "" {
		query = query.Where(dao.Issue{}.FullTextSearch(s.db, searchQuery))
	}

	var issues []dao.Issue
	resp, err := dao.PaginationRequest(
		offset,
		limit,
		query,
		&issues,
	)
	if err != nil {
		return EError(c, err)
	}

	resp.Result = utils.SliceToSlice(resp.Result.(*[]dao.Issue), func(i *dao.Issue) dto.Issue { return *i.ToDTO() })
	return c.JSON(http.StatusOK, resp)
}

// getDescendantIssueIDs:все задачи, которые являются потомками (или наследниками) указанной задачи
func (s *Services) getDescendantIssueIDs(tx *gorm.DB, issueID uuid.UUID) ([]string, error) {
	var descendantIssueIDs []string
	err := tx.Raw(`
		WITH RECURSIVE descendant_chain AS (
			SELECT id, parent_id
			FROM issues
			WHERE id = ? OR parent_id = ?
			UNION ALL
			SELECT i.id, i.parent_id
			FROM issues i
			INNER JOIN descendant_chain dc ON i.parent_id = dc.id
		)
		SELECT id FROM descendant_chain WHERE id != ?;
	`, issueID, issueID, issueID).Scan(&descendantIssueIDs).Error

	return descendantIssueIDs, err
}

// getRootAncestorID: Получение ID самого верхнего предка (корня) для указанной задачи
func (s *Services) getRootAncestorID(tx *gorm.DB, issueID uuid.UUID) (string, error) {
	var rootAncestorID string
	err := tx.Raw(`
		WITH RECURSIVE ancestor_chain AS (
			SELECT id, parent_id
			FROM issues
			WHERE id = ?
			UNION ALL
			SELECT i.id, i.parent_id
			FROM issues i
			INNER JOIN ancestor_chain ac ON i.id = ac.parent_id
			WHERE ac.parent_id IS NOT NULL
		)
		SELECT id FROM ancestor_chain
		WHERE parent_id IS NULL;
	`, issueID).Scan(&rootAncestorID).Error

	return rootAncestorID, err
}

// getBlockedIssueIDs: для получения всех задач, которые заблокированы указанной задачей.
func (s *Services) getBlockedIssueIDs(tx *gorm.DB, issueID uuid.UUID) ([]string, error) {
	var blockedIssueIDs []string
	err := tx.Raw(`
		WITH RECURSIVE blocked_chain AS (
			SELECT block_id
			FROM issue_blockers
			WHERE blocked_by_id = ?
			UNION ALL
			SELECT ib.block_id
			FROM issue_blockers ib
			INNER JOIN blocked_chain bc ON ib.blocked_by_id = bc.block_id
		)
		SELECT DISTINCT block_id FROM blocked_chain;
	`, issueID).Scan(&blockedIssueIDs).Error
	return blockedIssueIDs, err
}

// getBlockingIssueIDs: получение всех задач, которые блокируют указанную задачу.
func (s *Services) getBlockingIssueIDs(tx *gorm.DB, issueID uuid.UUID) ([]string, error) {
	var blockingIssueIDs []string
	err := tx.Raw(`
		WITH RECURSIVE blocking_chain AS (
			SELECT blocked_by_id
			FROM issue_blockers
			WHERE block_id = ?
			UNION ALL
			SELECT ib.blocked_by_id
			FROM issue_blockers ib
			INNER JOIN blocking_chain bc ON ib.block_id = bc.blocked_by_id
		)
		SELECT DISTINCT blocked_by_id FROM blocking_chain;
	`, issueID).Scan(&blockingIssueIDs).Error

	return blockingIssueIDs, err
}

// ############# Issue links methods ###################

// getIssueLinkList godoc
// @id getIssueLinkList
// @Summary Задачи (ссылки): получение списка ссылок в задаче
// @Description Возвращает список всех ссылок, прикрепленных к задаче
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Success 200 {array} dto.IssueLinkLight "Список ссылок"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/issue-links [get]
func (s *Services) getIssueLinkList(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	project := apiContext.GetProject()
	issue := apiContext.GetIssue()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}
	issueId := issue.ID

	var links []dao.IssueLink
	if err := s.DB(c).
		Where("project_id = ?", project.ID).Where("issue_id = ?", issueId).Order("created_at").Find(&links).Error; err != nil {
		return EError(c, err)
	}
	return c.JSON(
		http.StatusOK,
		utils.SliceToSlice(&links, func(il *dao.IssueLink) dto.IssueLinkLight { return *il.ToLightDTO() }),
	)
}

// createIssueLink godoc
// @id createIssueLink
// @Summary Задачи (ссылки): создание ссылки в задаче
// @Description Создает новую ссылку, прикрепленную к задаче
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param data body IssueLinkRequest true "Данные новой ссылки"
// @Success 200 {object} dto.IssueLinkLight "Созданная ссылка"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/issue-links [post]
func (s *Services) createIssueLink(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	project := apiContext.GetProject()
	issue := apiContext.GetIssue(apicontext.WithLinks())
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}
	user := apiContext.GetUser()

	var req IssueLinkRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return EError(c, err)
	}

	if req.Url == "" || req.Title == "" {
		return EErrorDefined(c, apierrors.ErrURLAndTitleRequired)
	}

	oldSnapshot := tracker.IssueToSnapshot(*issue)

	userID := uuid.NullUUID{UUID: user.ID, Valid: true}
	link := dao.IssueLink{
		Id:          dao.GenUUID(),
		Title:       req.Title,
		Url:         req.Url,
		CreatedById: userID,
		UpdatedById: userID,
		IssueId:     issue.ID,
		ProjectId:   project.ID,
		WorkspaceId: project.WorkspaceId,
	}

	if err := s.DB(c).Create(&link).Error; err != nil {
		return EError(c, err)
	}

	// Reload issue with updated links
	if err := s.DB(c).Preload("Links").Where("id = ?", issue.ID).First(&issue).Error; err != nil {
		return EError(c, err)
	}

	newSnapshot := tracker.IssueToSnapshot(*issue)

	if err := s.snapshotTracker.TrackChanges(types.LayerIssue, oldSnapshot, newSnapshot, issue, user); err != nil {
		errStack.GetError(c, err)
	}

	return c.JSON(http.StatusOK, link.ToLightDTO())
}

// updateIssueLink godoc
// @id updateIssueLink
// @Summary Задачи (ссылки): обновление ссылки в задаче
// @Description Обновляет существующую ссылку в задаче
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param linkId path string true "ID ссылки"
// @Param data body IssueLinkRequest true "Данные для обновления ссылки"
// @Success 200 {object} dto.IssueLinkLight "Обновленная ссылка"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/issue-links/{linkId} [patch]
func (s *Services) updateIssueLink(c echo.Context) error {

	user := apicontext.GetContext(c).GetUser()
	//issue := apicontext.GetContext(c).GetIssue(apicontext.WithLinks())

	linkId := c.Param("linkId")

	var oldLink dao.IssueLink
	if err := s.DB(c).Where("id = ?", linkId).First(&oldLink).Error; err != nil {
		return EError(c, err)
	}

	var issue dao.Issue
	if err := s.db.Where("id = ?", oldLink.IssueId).First(&issue).Error; err != nil {
		return EError(c, err)
	}

	oldSnapshot := tracker.LinkToSnapshot(&oldLink)

	var newLink IssueLinkRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&newLink); err != nil {
		return EError(c, err)
	}

	if newLink.Url == "" || newLink.Title == "" {
		return EErrorDefined(c, apierrors.ErrURLAndTitleRequired)
	}
	if newLink.Url == oldLink.Url && newLink.Title == oldLink.Title {
		return c.JSON(http.StatusOK, oldLink)
	}

	userID := uuid.NullUUID{UUID: user.ID, Valid: true}
	oldLink.UpdatedAt = time.Now()
	oldLink.UpdatedById = userID
	oldLink.Title = newLink.Title
	oldLink.Url = newLink.Url

	{ //rateLimit
		if hasRecentFieldUpdate(s.DB(c).Where("issue_id = ?", oldLink.IssueId), user.ID, "link_url", "link_title") {
			return EErrorDefined(c, apierrors.ErrUpdateTooFrequent)
		}
	}

	if err := s.DB(c).Omit(clause.Associations).Save(&oldLink).Error; err != nil {
		return EError(c, err)
	}

	if err := s.db.Preload("Links").Where("id = ?", issue.ID).First(&issue).Error; err != nil {
		errStack.GetError(c, err)
	}

	newSnapshot := tracker.LinkToSnapshot(&oldLink)

	if err := s.snapshotTracker.TrackChanges(types.LayerIssue, oldSnapshot, newSnapshot, issue, user); err != nil {
		return EError(c, err)
	}

	return c.JSON(http.StatusOK, oldLink.ToLightDTO())
}

// deleteIssueLink godoc
// @id deleteIssueLink
// @Summary Задачи (ссылки): удаление ссылки в задаче
// @Description Удаляет указанную ссылку, прикрепленную к задаче
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param linkId path string true "ID ссылки"
// @Success 200 "Ссылка успешно удалена"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/issue-links/{linkId} [delete]
func (s *Services) deleteIssueLink(c echo.Context) error {

	apiCtx := apicontext.GetContext(c)
	project := apiCtx.GetProject()
	issue := apiCtx.GetIssue(apicontext.WithLinks())
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}
	user := apiCtx.GetUser()
	issueId := issue.ID
	linkId := c.Param("linkId")

	var link dao.IssueLink

	if err := s.DB(c).Where("project_id = ?", project.ID).
		Where("issue_id = ?", issueId).
		Where("issue_links.id = ?", linkId).First(&link).Error; err != nil {
		return EError(c, err)
	}

	oldSnapshot := tracker.IssueToSnapshot(*issue)

	if err := s.DB(c).Delete(&link).Error; err != nil {
		return EError(c, err)
	}

	if err := s.DB(c).Preload("Links").Where("id = ?", issue.ID).First(&issue).Error; err != nil {
		return EError(c, err)
	}

	newSnapshot := tracker.IssueToSnapshot(*issue)

	if err := s.snapshotTracker.TrackChanges(types.LayerIssue, oldSnapshot, newSnapshot, issue, user); err != nil {
		return EError(c, err)
	}

	return c.NoContent(http.StatusOK)
}

// ############# Issue history methods ###################

// getIssueHistoryList godoc
// @id getIssueHistoryList
// @Summary Задачи: получение истории задачи
// @Description Возвращает историю изменений и комментариев для задачи, отсортированных по времени создания
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Success 200 {array} interface{} "История изменений и комментариев задачи"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/history [get]
func (s *Services) getIssueHistoryList(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	project := apiCtx.GetProject()
	issue := apiCtx.GetIssue()
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}
	issueId := issue.ID

	var issueActivities []dao.ActivityEvent
	if err := dao.LoadActivitiesBatched(s.DB(c).Preload(clause.Associations).
		Where("issue_id = ?", issueId).
		Where("project_id = ?", project.ID).
		Where("entity_type = ?", types.LayerIssue).
		Where("field != ?", actField.Comment.Field.String()).
		Order("created_at DESC"), &issueActivities); err != nil {
		return EError(c, err)
	}

	var issueComments []dao.IssueComment
	if err := s.visibleComments(c, s.DB(c).Model(&dao.IssueComment{})).Where("issue_comments.issue_id = ?", issueId).
		Where("issue_comments.project_id = ?", project.ID).
		Order("issue_comments.created_at DESC").Preload(clause.Associations).Find(&issueComments).Error; err != nil {
		return EError(c, err)
	}

	result := make([]interface{}, 0)
	for _, activity := range issueActivities {
		result = append(result, *activity.ToDTO())
	}
	for _, comment := range issueComments {
		result = append(result, *comment.ToDTO())
	}

	sort.Slice(result, func(i, j int) bool {
		var iTime, jTime time.Time
		if c, ok := result[i].(dto.ActivityEventFull); ok {
			iTime = c.CreatedAt
		} else {
			iTime = result[i].(dto.IssueComment).CreatedAt
		}

		if c, ok := result[j].(dto.ActivityEventFull); ok {
			jTime = c.CreatedAt
		} else {
			jTime = result[j].(dto.IssueComment).CreatedAt
		}

		return iTime.After(jTime)
	})

	return c.JSON(http.StatusOK, result)
}

// ############# Issue comments methods ###################

// getIssueCommentList godoc
// @id getIssueCommentList
// @Summary Задачи (комментарии): получение списка комментариев к задаче
// @Description Возвращает список комментариев к задаче с возможностью пагинации
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param offset query int false "Смещение для пагинации" default(0)
// @Param limit query int false "Лимит записей" default(100)
// @Success 200 {object} dao.PaginationResponse{result=[]dto.IssueComment} "Список комментариев с пагинацией и количеством реакций"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/comments [get]
func (s *Services) getIssueCommentList(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	project := apiContext.GetProject()
	issue := apiContext.GetIssue()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}
	issueId := issue.ID

	offset := 0
	limit := 100

	if err := echo.QueryParamsBinder(c).
		Int("offset", &offset).
		Int("limit", &limit).
		BindError(); err != nil {
		return EError(c, err)
	}

	query := s.visibleComments(c, s.DB(c)).
		Joins("Actor").
		Joins("OriginalComment").
		Joins("OriginalComment.Actor").
		Preload("Reactions").
		Where("issue_comments.project_id = ?", project.ID).
		Where("issue_comments.issue_id = ?", issueId).
		Order("issue_comments.created_at DESC")

	var comments []dao.IssueComment
	resp, err := dao.PaginationRequest(
		offset,
		limit,
		query,
		&comments,
	)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return EErrorDefined(c, apierrors.ErrIssueNotFound)
		}
		return EError(c, err)
	}

	resp.Result = utils.SliceToSlice(resp.Result.(*[]dao.IssueComment), func(ic *dao.IssueComment) *dto.IssueComment { return ic.ToDTO() })

	//TODO удалить после полного перехода на gen-ts-api
	commentsResp := struct {
		dao.PaginationResponse
		Comments any `json:"comments"`
	}{
		resp,
		resp.Result,
	}

	return c.JSON(http.StatusOK, commentsResp)
}

// createIssueComment godoc
// @Id createIssueComment
// @Summary Задачи (комментарии): добавление комментария к задаче
// @Description Добавляет новый комментарий к задаче с возможностью добавления вложений
// @Tags Issues
// @Security ApiKeyAuth
// @Accept multipart/form-data
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param comment formData string true "Текст комментария в формате JSON"
// @Param files formData file false "Вложения для комментария"
// @Success 201 {object} dto.IssueComment "Созданный комментарий"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 429 {object} apierrors.DefinedError "Слишком часто создаются комментарии"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/comments [post]
func (s *Services) createIssueComment(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	project := apiContext.GetProject()
	issue := apiContext.GetIssue()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}
	user := apiContext.GetUser()
	var lastCommentTime time.Time
	if err := s.DB(c).Select("created_at").
		Where("workspace_id = ?", issue.WorkspaceId).
		Where("actor_id = ?", user.ID).
		Order("created_at desc").
		Model(&dao.IssueComment{}).
		First(&lastCommentTime).Error; err != nil && err != gorm.ErrRecordNotFound {
		return EError(c, err)
	}
	if time.Since(lastCommentTime) <= commentsCooldown {
		return EErrorDefined(c, apierrors.ErrTooManyComments)
	}

	form, _ := c.MultipartForm()

	var comment dao.IssueComment

	// If comment without attachments
	if form == nil {
		if err := c.Bind(&comment); err != nil {
			return EError(c, err)
		}
	} else {
		// else get comment data from "comment" value
		if c.FormValue("comment") == "" {
			//TODO: defined error
			return EError(c, nil)
		}
		if err := json.Unmarshal([]byte(c.FormValue("comment")), &comment); err != nil {
			return EError(c, err)
		}

		if !limiter.Limiter.CanAddAttachment(project.WorkspaceId) {
			return EErrorDefined(c, apierrors.ErrAssetsLimitExceed)
		}
	}

	if comment.CommentHtml.StripTags() == "" && comment.CommentStripped == "" {
		return EErrorDefined(c, apierrors.ErrIssueCommentEmpty)
	}

	userID := uuid.NullUUID{UUID: user.ID, Valid: true}
	comment.Id = dao.GenUUID()
	comment.ProjectId = project.ID
	comment.Project = project
	comment.IssueId = issue.ID
	comment.WorkspaceId = project.WorkspaceId
	comment.Workspace = issue.Workspace
	comment.ActorId = userID
	comment.Issue = issue
	comment.CommentStripped = types.RemoveInvisibleChars(comment.CommentStripped)

	if err := s.policy.BeforeCommentCreate(c.Request().Context(), apiContext, *issue, comment); err != nil {
		return EError(c, err)
	}

	if err := s.DB(c).Transaction(func(tx *gorm.DB) error {
		if err := tx.Omit(clause.Associations).Create(&comment).Error; err != nil {
			return err
		}

		issue.UpdatedAt = time.Now()
		if err := tx.Select("updated_at").Updates(issue).Error; err != nil {
			return err
		}

		if form != nil {
			// Save issue attachments to
			for _, f := range form.File["files"] {
				fileAsset := dao.FileAsset{
					Id:          dao.GenUUID(),
					CreatedAt:   time.Now(),
					CreatedById: userID,
					Name:        f.Filename,
					FileSize:    int(f.Size),
					WorkspaceId: uuid.NullUUID{UUID: issue.WorkspaceId, Valid: true},
					CommentId:   uuid.NullUUID{UUID: comment.Id, Valid: true},
				}

				if err := s.uploadAssetForm(tx, f, &fileAsset,
					filestorage.Metadata{
						WorkspaceId: issue.WorkspaceId.String(),
						ProjectId:   issue.ProjectId.String(),
						IssueId:     issue.ID.String(),
					}); err != nil {
					return err
				}

				comment.Attachments = append(comment.Attachments, fileAsset)
			}
		}

		var authorOriginalComment *dao.User
		var replyNotMember bool
		if comment.ReplyToCommentId.Valid {
			if err := tx.Where(
				"id = (?)", tx.
					Select("actor_id").
					Model(&dao.IssueComment{}).
					Where("id = ?", comment.ReplyToCommentId.UUID)).
				First(&authorOriginalComment).Error; err != nil {
				return err
			}
			authorId := authorOriginalComment.ID
			if authorOriginalComment.ID != issue.CreatedById {
				for _, id := range issue.AssigneeIDs {
					if id == authorId {
						replyNotMember = true
						break
					}
				}
				for _, id := range issue.WatcherIDs {
					if id == authorId {
						replyNotMember = true
						break
					}
				}
			} else {
				replyNotMember = true
			}
			if !replyNotMember {
				if notify, countNotify, err := notifications.CreateUserNotificationAddComment(tx, authorOriginalComment.ID, comment); err == nil {
					s.notificationsService.Ws.Send(authorOriginalComment.ID, notify.ID, comment, countNotify)
				}
			}
		}

		users, err := dao.GetMentionedUsersLimitProject(tx, comment.CommentHtml, comment.ProjectId)
		if err != nil {
			return err
		}
		comment.Actor = user
		for _, u := range users {
			if authorOriginalComment != nil && !replyNotMember {
				if u.ID == authorOriginalComment.ID {
					continue
				}
			}

			if notify, countNotify, err := notifications.CreateUserNotificationAddComment(tx, u.ID, comment); err == nil {
				s.notificationsService.Ws.Send(u.ID, notify.ID, notifications.Mention{IssueComment: comment}, countNotify)
			}
		}

		return nil
	}); err != nil {
		return EError(c, err)
	}

	newSnapshot := tracker.CommentToSnapshot(&comment)
	err := s.snapshotTracker.TrackChanges(types.LayerIssue, nil, newSnapshot, issue, user)

	if err != nil {
		errStack.GetError(c, err)
	}

	// Комментарий уже сохранён: after-хук его не отменяет, отказ — только в лог.
	if err := s.policy.AfterCommentCreate(c.Request().Context(), apiContext, *issue, comment); err != nil {
		slog.ErrorContext(c.Request().Context(), "After comment create hook", "err", err)
	}

	return c.JSON(http.StatusCreated, comment.ToDTO())
}

// getIssueComment godoc
// @id getIssueComment
// @Summary Задачи (комментарии): получение комментария к задаче
// @Description Получает данные комментария к задаче
// @Tags Issues
// @Security ApiKeyAuth
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param commentId path string true "ID комментария"
// @Success 200 {object} dto.IssueComment "Комментарий"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/comments/{commentId} [get]
func (s *Services) getIssueComment(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	project := apiContext.GetProject()
	issue := apiContext.GetIssue()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}
	issueId := issue.ID
	commentId := c.Param("commentId")

	query := s.visibleComments(c, s.DB(c)).
		Joins("Actor").
		Joins("OriginalComment").
		Joins("OriginalComment.Actor").
		Preload("Reactions").
		Where("issue_comments.project_id = ?", project.ID).
		Where("issue_comments.issue_id = ?", issueId).
		Where("issue_comments.id = ? or issue_comments.original_id = ?", commentId, commentId).
		Order("issue_comments.created_at DESC")

	var comment dao.IssueComment
	if err := query.First(&comment).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return EErrorDefined(c, apierrors.ErrIssueCommentNotFound)
		}
		return EError(c, err)
	}

	return c.JSON(http.StatusOK, comment.ToDTO())
}

// getIssueCommentUpdateList godoc
// @id getIssueCommentUpdateList
// @Summary Задачи (комментарии): получение истории изменения комментария к задаче
// @Description Получает данные истории изменения комментария к задаче
// @Tags Issues
// @Security ApiKeyAuth
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param commentId path string true "ID комментария"
// @Param offset query int false "Смещение для пагинации" default(0)
// @Param limit query int false "Лимит записей" default(100)
// @Success 200 {object} dao.PaginationResponse{result=[]dto.CommentHistory} "Список с пагинацией"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/comments/{commentId}/history [get]
func (s *Services) getIssueCommentUpdateList(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	project := apiCtx.GetProject()
	issue := apiCtx.GetIssue()
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}
	issueId := issue.ID
	commentId := c.Param("commentId")

	offset := -1
	limit := 100

	if err := echo.QueryParamsBinder(c).
		Int("offset", &offset).
		Int("limit", &limit).BindError(); err != nil {
		return EError(c, err)
	}

	var comments []dao.ActivityEvent
	queryHistory := s.visibleCommentEvents(c, s.DB(c)).
		Joins("Actor").
		Where("activity_events.project_id = ?", project.ID).
		Where("activity_events.issue_id = ?", issueId).
		Where("activity_events.new_identifier = ? ", commentId).
		Where("entity_type = ?", types.LayerIssue).
		Order("activity_events.created_at DESC")

	resp, err := dao.PaginationRequest(
		offset,
		limit,
		queryHistory,
		&comments,
	)
	if err != nil {
		return EError(c, err)
	}

	commentHistory := utils.SliceToSlice(resp.Result.(*[]dao.ActivityEvent),
		func(i *dao.ActivityEvent) dto.CommentHistory {

			var commentUUId uuid.NullUUID
			if i.NewIssueComment != nil {
				commentUUId.UUID = i.NewIssueComment.Id
				commentUUId.Valid = true
			}

			comment := types.RedactorHTML{Body: i.NewValue}

			commentHistory := dto.CommentHistory{
				CommentHtml:     comment,
				CommentStripped: comment.StripTags(),
				UpdatedById:     i.ActorID,
				ActorUpdate:     i.Actor.ToLightDTO(),
				CommentId:       commentUUId,
				CreatedAt:       i.CreatedAt,
				Attachments:     nil,
			}

			query := s.DB(c).Where("workspace_id = ?", i.WorkspaceID).
				Where("comment_id = ?", i.NewIssueComment.Id)

			currentFiles, _ := dao.GetFileAssetFromDescription(query, &comment.Body)
			commentHistory.Attachments = utils.SliceToSlice(&currentFiles, func(f *dao.FileAsset) dto.FileAsset { return *f.ToDTO() })
			return commentHistory
		})

	resp.Result = commentHistory

	return c.JSON(http.StatusOK, resp)
}

// updateIssueComment godoc
// @id updateIssueComment
// @Summary Задачи (комментарии): изменение комментария к задаче
// @Description Изменяет текст и вложения для указанного комментария задачи
// @Tags Issues
// @Security ApiKeyAuth
// @Accept multipart/form-data
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param commentId path string true "ID комментария"
// @Param comment formData string true "Обновленный текст комментария в формате JSON"
// @Param files formData file false "Новые вложения для комментария"
// @Success 200 {object} dto.IssueComment "Обновленный комментарий"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/comments/{commentId} [patch]
func (s *Services) updateIssueComment(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	issue := apiCtx.GetIssue()
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}
	user := apiCtx.GetUser()
	commentId := c.Param("commentId")
	var oldSnapshot, newSnapshot tracker.CommentSnapshot
	var comment dao.IssueComment
	var commentOld dao.IssueComment
	if err := s.DB(c).
		Where("id = ?", commentId).Preload(clause.Associations).Preload("Issue.Workspace").Find(&commentOld).Error; err != nil {
		return EError(c, err)
	}

	// Править комментарий может только его автор — это правило зависит
	// от самого комментария, поэтому проверяется с объектом действия.
	if err := s.policy.Authorize(
		c.Request().Context(),
		engine.ActionIssueCommentUpdate,
		apiCtx,
		policy.On(&commentOld),
	); err != nil {
		return EErrorDefined(c, apierrors.ErrCommentEditForbidden)
	}
	oldSnapshot = tracker.CommentToSnapshot(&commentOld)

	form, _ := c.MultipartForm()

	// If comment without attachments
	if form == nil {
		if err := c.Bind(&comment); err != nil {
			return EError(c, err)
		}
	} else {
		// else get comment data from "comment" value
		if c.FormValue("comment") == "" {
			//TODO: defined error
			return EError(c, nil)
		}
		if err := json.Unmarshal([]byte(c.FormValue("comment")), &comment); err != nil {
			return EError(c, err)
		}

		if !limiter.Limiter.CanAddAttachment(issue.WorkspaceId) {
			return EErrorDefined(c, apierrors.ErrAssetsLimitExceed)
		}
	}

	if commentOld.CommentHtml.Body == comment.CommentHtml.Body {
		return c.JSON(http.StatusOK, commentOld)
	}

	if comment.CommentHtml.StripTags() == "" && comment.CommentStripped == "" {
		return EErrorDefined(c, apierrors.ErrIssueCommentEmpty)
	}

	userID := uuid.NullUUID{UUID: user.ID, Valid: true}
	if err := s.DB(c).Transaction(func(tx *gorm.DB) error {
		commentOld.Attachments = comment.Attachments
		commentOld.CommentHtml = comment.CommentHtml
		commentOld.CommentStripped = comment.CommentStripped
		commentOld.ReplyToCommentId = comment.ReplyToCommentId
		commentOld.UpdatedById = userID

		if err := tx.Omit(clause.Associations).Save(&commentOld).Error; err != nil {
			return err
		}
		newSnapshot = tracker.CommentToSnapshot(&commentOld)

		if form != nil {
			// Save issue attachments to
			for _, f := range form.File["files"] {
				fileAsset := dao.FileAsset{
					Id:          dao.GenUUID(),
					CreatedAt:   time.Now(),
					CreatedById: userID,
					Name:        f.Filename,
					FileSize:    int(f.Size),
					WorkspaceId: uuid.NullUUID{UUID: issue.WorkspaceId, Valid: true},
					CommentId:   uuid.NullUUID{UUID: commentOld.Id, Valid: true},
				}

				if err := s.uploadAssetForm(tx, f, &fileAsset,
					filestorage.Metadata{
						WorkspaceId: issue.WorkspaceId.String(),
						ProjectId:   issue.ProjectId.String(),
						IssueId:     issue.ID.String(),
					}); err != nil {
					return err
				}

				commentOld.Attachments = append(commentOld.Attachments, fileAsset)
			}
		}

		var authorOriginalComment *dao.User
		var replyNotMember bool
		if comment.ReplyToCommentId.Valid {
			if err := tx.Where(
				"id = (?)", tx.
					Select("actor_id").
					Model(&dao.IssueComment{}).
					Where("id = ?", comment.ReplyToCommentId.UUID)).
				First(&authorOriginalComment).Error; err != nil {
				return err
			}
			authorId := authorOriginalComment.ID
			if authorOriginalComment.ID != issue.CreatedById {
				for _, id := range issue.AssigneeIDs {
					if id == authorId {
						replyNotMember = true
						break
					}
				}
				for _, id := range issue.WatcherIDs {
					if id == authorId {
						replyNotMember = true
						break
					}
				}
			} else {
				replyNotMember = true
			}
			if !replyNotMember {
				commentUUID := uuid.Must(uuid.FromString(commentId))
				comment.Id = commentUUID
				comment.IssueId = issue.ID
				comment.WorkspaceId = issue.WorkspaceId
				comment.Issue = issue
				if notify, countNotify, err := notifications.CreateUserNotificationAddComment(tx, authorOriginalComment.ID, comment); err == nil {
					s.notificationsService.Ws.Send(authorOriginalComment.ID, notify.ID, comment, countNotify)
				}
			}
		}

		users, err := dao.GetMentionedUsersLimitProject(tx, commentOld.CommentHtml, commentOld.ProjectId)
		if err != nil {
			return err
		}
		commentOld.Actor = user
		for _, u := range users {
			if authorOriginalComment != nil && !replyNotMember {
				if u.ID == authorOriginalComment.ID {
					continue
				}
			}
			if notify, countNotify, err := notifications.CreateUserNotificationAddComment(tx, u.ID, commentOld); err == nil {
				s.notificationsService.Ws.Send(u.ID, notify.ID, commentOld, countNotify)
			}
		}

		return nil
	}); err != nil {
		return EError(c, err)
	}

	err := s.snapshotTracker.TrackChanges(types.LayerIssue, oldSnapshot, newSnapshot, issue, user)
	if err != nil {
		errStack.GetError(c, err)
	}

	return c.JSON(http.StatusOK, commentOld.ToDTO())
}

// deleteIssueComment godoc
// @id deleteIssueComment
// @Summary Задачи(комментарии): удаление комментария к задаче
// @Description Удаляет указанный комментарий из задачи
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param commentId path string true "ID комментария"
// @Success 204 "Комментарий успешно удален"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/comments/{commentId} [delete]
func (s *Services) deleteIssueComment(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	project := apiCtx.GetProject()
	issue := apiCtx.GetIssue()
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}
	user := apiCtx.GetUser()
	issueId := issue.ID
	commentId := c.Param("commentId")

	var comment dao.IssueComment
	if err := s.DB(c).Where("project_id = ?", project.ID).
		Where("issue_id = ?", issueId).
		Where("id = ?", commentId).
		Preload("Attachments").
		First(&comment).Error; err != nil {
		return EError(c, err)
	}

	oldSnapshot := tracker.CommentToSnapshot(&comment)

	if err := s.policy.Authorize(
		c.Request().Context(),
		engine.ActionIssueCommentDelete,
		apiCtx,
		policy.On(&comment),
	); err != nil {
		return EErrorDefined(c, apierrors.ErrCommentEditForbidden)
	}

	if err := s.db.Delete(&comment).Error; err != nil {
		return EError(c, err)
	}

	err := s.snapshotTracker.TrackChanges(types.LayerIssue, oldSnapshot, nil, issue, user)
	if err != nil {
		errStack.GetError(c, err)
	}

	return c.NoContent(http.StatusOK)
}

// ############# Methods for comment (issue) reactions ###################

// addCommentReaction godoc
// @id addCommentReaction
// @Summary Задачи (комментарии): добавление реакции к комментарию
// @Description Добавляет реакцию пользователя к комментарию задачи
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param commentId path string true "ID комментария"
// @Param data body map[string]string true "Реакция (пример: 👍, 👎, ❤️)"
// @Success 201 {object} dto.CommentReaction "Созданная реакция"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса или реакция"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/comments/{commentId}/reactions [post]
func (s *Services) addCommentReaction(c echo.Context) error {
	user := apicontext.GetContext(c).GetUser()
	commentId := c.Param("commentId")

	var reactionRequest ReactionRequest

	if err := c.Bind(&reactionRequest); err != nil {
		return EError(c, err)
	}

	if !validReactions[reactionRequest.Reaction] {
		return EErrorDefined(c, apierrors.ErrInvalidReaction)
	}

	// Проверяем, есть ли уже такая реакция от пользователя
	var existingReaction dao.CommentReaction
	err := s.DB(c).Where("user_id = ? AND comment_id = ? AND reaction = ?", user.ID, commentId, reactionRequest.Reaction).First(&existingReaction).Error
	if err == nil {
		return c.JSON(http.StatusOK, existingReaction)
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return EError(c, err)
	}

	// Создаем новую реакцию
	commentUUID := uuid.Must(uuid.FromString(commentId))
	reaction := dao.CommentReaction{
		Id:        dao.GenUUID(),
		CreatedAt: time.Now(),
		UserId:    user.ID,
		CommentId: commentUUID,
		Reaction:  reactionRequest.Reaction,
	}

	if err := s.DB(c).Create(&reaction).Error; err != nil {
		return EError(c, err)
	}

	return c.JSON(http.StatusCreated, reaction.ToDTO())
}

// removeCommentReaction godoc
// @id removeCommentReaction
// @Summary Задачи (комментарии): удаление реакции с комментария
// @Description Удаляет указанную реакцию пользователя с комментария задачи
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param commentId path string true "ID комментария"
// @Param reaction path string true "Реакция для удаления (пример: 👍, 👎, ❤️)"
// @Success 204 "Реакция успешно удалена"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/comments/{commentId}/reactions/{reaction} [delete]
func (s *Services) removeCommentReaction(c echo.Context) error {
	user := apicontext.GetContext(c).GetUser()
	commentId := c.Param("commentId")
	reactionStr := strings.TrimSuffix(c.Param("reaction"), "/")

	if err := s.DB(c).Where("user_id = ? AND comment_id = ? AND reaction = ?",
		user.ID, commentId, reactionStr).Delete(&dao.CommentReaction{}).Error; err != nil {
		return EError(c, err)
	}

	return c.NoContent(http.StatusNoContent)
}

// ############# Activities methods ###################

// getIssueActivityList godoc
// @id getIssueActivityList
// @Summary Задачи: получение активности по задаче
// @Description Возвращает активность по задаче без учета комментариев. Без параметра field — все события, кроме смены статуса и записей работ; их отдают отдельные значения field
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param offset query int false "Смещение для пагинации" default(0)
// @Param limit query int false "Лимит записей" default(100)
// @Param field query string false "Отбор событий: state — только смена статуса, worklog — только записи работ (время, день и комментарий); не задан — все остальные события"
// @Success 200 {object} dao.PaginationResponse{result=[]dto.ActivityEventFull} "Список активностей с пагинацией"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/activities [get]
func (s *Services) getIssueActivityList(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	project := apiCtx.GetProject()
	curIssue := apiCtx.GetIssue()
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}
	projectId := project.ID
	issueId := curIssue.ID

	offset := 0
	limit := 100
	field := ""

	if err := echo.QueryParamsBinder(c).
		Int("offset", &offset).
		Int("limit", &limit).
		String("field", &field).
		BindError(); err != nil {
		return EError(c, err)
	}

	query := s.visibleCommentEvents(c, s.db).
		Joins("Issue").
		Joins("Actor").
		Joins("Project").
		Joins("Workspace").
		Where("activity_events.project_id = ?", projectId).
		Where("activity_events.issue_id = ?", issueId).
		Where("activity_events.entity_type = ?", types.LayerIssue).
		Order("activity_events.created_at DESC")

	if field == "state" {
		query = query.Select("activity_events.*, round(extract('epoch' from activity_events.created_at - (LAG(activity_events.created_at, 1, \"Issue\".created_at) over (order by activity_events.created_at))) * 1000) as state_lag")
	} else {
		// Для остальных случаев state_lag будет NULL
		query = query.Select("activity_events.*, NULL as state_lag")
	}

	// Смена статуса и записи работ показываются отдельно от общей ленты.
	switch field {
	case "":
		query = query.Where("activity_events.field NOT IN ?",
			slices.Concat([]actField.ActivityField{actField.Status.Field}, actField.WorklogFields))
	case actField.Worklog.Field.String():
		query = query.Where("activity_events.field IN ?", actField.WorklogFields)
	default:
		query = query.Where("activity_events.field = ?", actField.Status.Field.String())
	}

	type events struct {
		dao.ActivityEvent
		StateLag *int `json:"state_lag,omitempty" gorm:"state_lag"`
	}

	toDto := func(fa *events) *dto.ActivityEventFull {
		if fa == nil {
			return nil
		}

		res := fa.ToDTO()
		if fa.StateLag != nil {
			res.StateLag = *fa.StateLag

		}
		return res
	}

	var activities2 []events

	res, err := dao.PaginationRequest(offset, limit, query, &activities2)
	if err != nil {
		return EError(c, err)
	}

	res.Result = utils.SliceToSlice(res.Result.(*[]events), func(ea *events) dto.ActivityEventFull { return *toDto(ea) })

	return c.JSON(http.StatusOK, map[string]interface{}{
		"offset":     res.Offset,
		"limit":      res.Limit,
		"count":      res.Count,
		"activities": res.Result,
	})
}

// ############# Issue attachments methods ###################

// getIssueAttachmentList godoc
// @id getIssueAttachmentList
// @Summary Задачи (вложения): получение вложений задачи
// @Description Возвращает список всех вложений, прикрепленных к задаче
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Success 200 {array} dao.PaginationResponse{result=[]dto.Attachment}  "Список вложений"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/issue-attachments [get]
func (s *Services) getIssueAttachmentList(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	project := apiCtx.GetProject()
	issue := apiCtx.GetIssue()
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}
	issueId := issue.ID

	var attachments []dao.IssueAttachment
	if err := s.DB(c).
		Joins("Asset").
		Where("issue_attachments.project_id = ?", project.ID).
		Where("issue_attachments.issue_id = ?", issueId).
		Order("issue_attachments.created_at").
		Find(&attachments).Error; err != nil {
		return EError(c, err)
	}
	return c.JSON(
		http.StatusOK,
		utils.SliceToSlice(&attachments, func(ia *dao.IssueAttachment) dto.Attachment { return *ia.ToLightDTO() }),
	)
}

// createIssueAttachments godoc
// @id createIssueAttachments
// @Summary Задачи (вложения): загрузка вложения в задачу
// @Description Загружает новое вложение и прикрепляет его к задаче
// @Tags Issues
// @Security ApiKeyAuth
// @Accept multipart/form-data
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param asset formData file true "Файл для загрузки"
// @Success 201 {object} dto.Attachment "Созданное вложение"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/issue-attachments [post]
func (s *Services) createIssueAttachments(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	project := apiCtx.GetProject()
	issue := apiCtx.GetIssue()
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}
	user := apiCtx.GetUser()

	if !limiter.Limiter.CanAddAttachment(project.WorkspaceId) {
		return EErrorDefined(c, apierrors.ErrAssetsLimitExceed)
	}

	asset, err := c.FormFile("asset")
	if err != nil {
		return EError(c, err)
	}

	// Право на вложение вообще проверено на роуте; здесь — на этот файл:
	// движок может ограничить тип, размер и суммарный объём вложений.
	upload := s.attachmentUpload(s.DB(c), issue.ID, asset.Filename, asset.Header.Get("Content-Type"), asset.Size)
	if err := s.policy.Authorize(c.Request().Context(), engine.ActionIssueAttachmentAdd, apiCtx, policy.On(upload)); err != nil {
		return EErrorDefined(c, apierrors.ErrNotEnoughRights)
	}

	assetSrc, err := asset.Open()
	if err != nil {
		return EError(c, err)
	}

	fileName := asset.Filename

	if decodedFilename, err := url.QueryUnescape(asset.Filename); err == nil {
		fileName = decodedFilename
	}

	assetName := dao.GenUUID()

	attributes := make(map[string]interface{})
	attributes["name"] = fileName
	attributes["size"] = asset.Size

	if err := s.storage.SaveReader(
		assetSrc,
		asset.Size,
		assetName,
		asset.Header.Get("Content-Type"),
		&filestorage.Metadata{
			WorkspaceId: issue.WorkspaceId.String(),
			ProjectId:   issue.ProjectId.String(),
			IssueId:     issue.ID.String(),
		},
	); err != nil {
		return EError(c, err)
	}

	issueAttachment := dao.IssueAttachment{
		Id:          dao.GenUUID(),
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
		CreatedById: uuid.NullUUID{UUID: user.ID, Valid: true},
		UpdatedById: uuid.NullUUID{UUID: user.ID, Valid: true},
		Attributes:  attributes,
		AssetId:     assetName,
		IssueId:     issue.ID,
		ProjectId:   project.ID,
		WorkspaceId: issue.WorkspaceId,
	}

	issueAttachment.Asset = &dao.FileAsset{
		Id:          assetName,
		CreatedById: uuid.NullUUID{UUID: user.ID, Valid: true},
		WorkspaceId: uuid.NullUUID{UUID: issue.WorkspaceId, Valid: true},
		Name:        asset.Filename,
		FileSize:    int(asset.Size),
	}

	if err := s.DB(c).Transaction(func(tx *gorm.DB) error {

		if err := tx.Create(&issueAttachment.Asset).Error; err != nil {
			return err
		}

		if err := tx.Create(&issueAttachment).Error; err != nil {
			return err
		}
		return nil
	}); err != nil {
		return EError(c, err)
	}

	newSnapshot := tracker.AttachmentToSnapshot(&issueAttachment)
	err = s.snapshotTracker.TrackChanges(types.LayerIssue, nil, newSnapshot, issue, user)
	if err != nil {
		errStack.GetError(c, err)
	}
	return c.JSON(http.StatusCreated, issueAttachment.ToLightDTO())
}

// downloadIssueAttachments godoc
// @id downloadIssueAttachments
// @Summary Задачи (вложения): скачать все вложения в ZIP
// @Description Скачивает все вложения задачи в виде ZIP-архива
// @Tags Issues
// @Security ApiKeyAuth
// @Produce application/zip
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param asset formData file true "Файл для загрузки"
// @Success 200 {file} binary "ZIP-файл со всеми вложениями"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/issue-attachments/all/ [get]
func (s *Services) downloadIssueAttachments(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	project := apiCtx.GetProject()
	issue := apiCtx.GetIssue()
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}
	issueId := issue.ID

	var attachments []dao.IssueAttachment
	if err := s.DB(c).
		Joins("Asset").
		Where("issue_attachments.project_id = ?", project.ID).
		Where("issue_attachments.issue_id = ?", issueId).
		Order("issue_attachments.created_at").
		Find(&attachments).Error; err != nil {
		return EError(c, err)
	}

	var sumSize int
	for _, attachment := range attachments {
		sumSize += attachment.Asset.FileSize
	}

	if sumSize > apierrors.AttachmentsZipMaxSizeMB*1024*1024 {
		return EErrorDefined(c, apierrors.ErrTooHeavyAttachmentsZip)
	}

	fileName := fmt.Sprintf("%s_attachments_%s.zip", issue.GetString(), time.Now().Format("2006-01-02_15-04-05"))

	c.Response().Header().Set(echo.HeaderContentType, "application/zip")
	c.Response().Header().Set(echo.HeaderContentDisposition, fmt.Sprintf("attachment; filename=\"%s\"", fileName))
	c.Response().WriteHeader(http.StatusOK)

	w := zip.NewWriter(c.Response())

	for _, attachment := range attachments {
		attachR, err := s.storage.LoadReader(attachment.AssetId)
		if err != nil {
			attachR.Close()
			return EError(c, err)
		}
		attachW, err := w.CreateHeader(&zip.FileHeader{
			Name:     attachment.Asset.Name,
			Modified: attachment.CreatedAt,
			Comment:  "Created by AIPlan. https://plan.aisa.ru",
		})
		if err != nil {
			attachR.Close()
			return EError(c, err)
		}

		if _, err := io.Copy(attachW, attachR); err != nil {
			attachR.Close()
			return EError(c, err)
		}
		attachR.Close()
		c.Response().Flush()
	}
	w.Close()

	return nil
}

// deleteIssueAttachment godoc
// @id deleteIssueAttachment
// @Summary Задачи (вложения): удаление вложения из задачи
// @Description Удаляет указанное вложение, прикрепленное к задаче
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param attachmentId path string true "ID вложения"
// @Success 200 "Вложение успешно удалено"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/issue-attachments/{attachmentId} [delete]
func (s *Services) deleteIssueAttachment(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	project := apiCtx.GetProject()
	issue := apiCtx.GetIssue()
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}
	user := apiCtx.GetUser()
	attachmentId := c.Param("attachmentId")

	var attachment dao.IssueAttachment
	if err := s.DB(c).
		Preload("Project").
		Preload("Asset").
		Where("project_id = ?", project.ID).
		Where("issue_id = ?", issue.ID).
		Where("issue_attachments.id = ?", attachmentId).
		Find(&attachment).Error; err != nil {
		return EError(c, err)
	}

	if err := s.policy.Authorize(
		c.Request().Context(),
		engine.ActionIssueAttachmentDelete,
		apiCtx,
		policy.On(&attachment),
	); err != nil {
		return EError(c, err)
	}
	oldSnapshot := tracker.AttachmentToSnapshot(&attachment)

	if err := s.DB(c).Omit(clause.Associations).Delete(&attachment).Error; err != nil {
		return EError(c, err)
	}

	err := s.snapshotTracker.TrackChanges(types.LayerIssue, oldSnapshot, nil, issue, user)
	if err != nil {
		errStack.GetError(c, err)
	}
	return c.NoContent(http.StatusOK)
}

// getIssueLinkedIssueList godoc
// @id getIssueLinkedIssueList
// @Summary Задачи: получение связанных задач
// @Description Возвращает список задач, связанных с указанной задачей
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Success 200 {array} dto.Issue "Список связанных задач"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/linked-issues [get]
func (s *Services) getIssueLinkedIssueList(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	issue := apiCtx.GetIssue(apicontext.WithLinkedIssues())
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}

	var issues []dao.Issue
	if err := s.visibleIssues(c, s.DB(c).Model(&dao.Issue{})).Where("issues.project_id = ?", issue.ProjectId).
		Preload(clause.Associations).
		Where("issues.id in (?)", issue.LinkedIssuesIDs).
		Order("sequence_id").Find(&issues).Error; err != nil {
		return EError(c, err)
	}
	return c.JSON(
		http.StatusOK,
		utils.SliceToSlice(&issues, func(il *dao.Issue) dto.Issue { return *il.ToDTO() }),
	)
}

// addIssueLinkedIssueList godoc
// @id addIssueLinkedIssueList
// @Summary Задачи: установка связанных задач
// @Description Устанавливает список связанных задач для указанной задачи
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param data body LinkedIssuesIds true "Идентификаторы связанных задач"
// @Success 200 {array} dto.IssueLight "Обновленный список связанных задач"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/linked-issues [post]
func (s *Services) addIssueLinkedIssueList(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	issue := apiCtx.GetIssue(apicontext.WithLinkedIssues())
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}
	user := apiCtx.GetUser()

	var param LinkedIssuesIds
	if err := c.Bind(&param); err != nil {
		return EError(c, err)
	}

	oldSnapshot := tracker.IssueToSnapshot(*issue)

	var issues []dao.Issue
	if err := s.DB(c).Transaction(func(tx *gorm.DB) error {
		// Clean all links with this issue
		if err := tx.Where("id1 = ? or id2 = ?", issue.ID, issue.ID).Delete(&dao.LinkedIssues{}).Error; err != nil {
			return err
		}

		for _, newId := range param.IssueIDs {
			if err := issue.AddLinkedIssue(tx, newId); err != nil {
				return err
			}
		}

		if err := issue.FetchLinkedIssues(tx); err != nil {
			return err
		}

		if err := tx.Where("id in (?)", issue.LinkedIssuesIDs).Find(&issues).Error; err != nil {
			return err
		}
		issue.LinkedIssues = issues

		return nil
	}); err != nil {
		return EError(c, err)
	}

	newSnapshot := tracker.IssueToSnapshot(*issue)

	if err := s.snapshotTracker.TrackChanges(types.LayerIssue, oldSnapshot, newSnapshot, issue, user); err != nil {
		errStack.GetError(c, err)
	}

	return c.JSON(
		http.StatusOK,
		utils.SliceToSlice(&issues, func(i *dao.Issue) dto.IssueLight { return *i.ToLightDTO() }),
	)
}

// getIssuePdf godoc
// @id getIssuePdf
// @Summary Задачи: Получение PDF-файла задачи
// @Description Возвращает PDF-файл в соответствии с заданными параметрами
// @Tags Issues
// @Security ApiKeyAuth
// @Accept json
// @Produce application/pdf
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Success 200 {file} binary "PDF-файл задачи"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/pdf [get]
func (s *Services) getIssuePdf(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	issue := apiCtx.GetIssue(apicontext.WithAll())
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}

	c.Response().Header().Add("Content-Disposition", fmt.Sprintf("attachment; filename=%s.pdf", issue.String()))

	var comments []dao.IssueComment
	if err := s.DB(c).
		Joins("Actor").
		Joins("OriginalComment").
		Joins("OriginalComment.Actor").
		Where("issue_comments.issue_id = ?", issue.ID).
		Order("issue_comments.created_at DESC").
		Find(&comments).Error; err != nil {
		return EError(c, err)
	}

	var buf bytes.Buffer
	if err := export.IssueToFPDF(issue, cfg.WebURL.URL, &buf, comments...); err != nil {
		return EError(c, err)
	}

	return c.Blob(http.StatusOK, "application/pdf", buf.Bytes())
}

// issueDescriptionLock godoc
// @id issueDescriptionLock
// @Summary Задачи: Блокировка описания задачи за пользователем
// @Description Блокирует описание задачи за вызвавшим пользователем, так что только он сможет сохранять описание
// @Tags Issues
// @Security ApiKeyAuth
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Success 200 {object} dto.IssueLockResponse "Описание успешно заблокировано"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 409 {object} dto.IssueLockResponse "Описание заблокировано другим пользователем"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/description-lock [post]
func (s *Services) issueDescriptionLock(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	issue := apiCtx.GetIssue()
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}
	user := apiCtx.GetUser()

	return s.DB(c).Transaction(func(tx *gorm.DB) error {
		// Remove old locks for this issue
		if err := tx.Where("issue_id = ? and locked_until < NOW()", issue.ID).Delete(&dao.IssueDescriptionLock{}).Error; err != nil {
			return EError(c, err)
		}

		var lock dao.IssueDescriptionLock
		if err := tx.Where("issue_id = ?", issue.ID).Joins("User").First(&lock).Error; err != nil {
			if err == gorm.ErrRecordNotFound {
				// No lock
				lock := dao.IssueDescriptionLock{
					UserId:      user.ID,
					IssueId:     issue.ID,
					LockedUntil: time.Now().Add(descriptionLockTime),
				}

				if err := tx.Create(&lock).Error; err != nil {
					return EError(c, err)
				}

				return c.JSON(http.StatusOK, dto.IssueLockResponse{
					Locked:      true,
					LockedUntil: lock.LockedUntil,
				})
			}
			return EError(c, err)
		}
		// Lock exist
		return c.JSON(http.StatusConflict, dto.IssueLockResponse{
			Locked:      false,
			LockedBy:    lock.User.ToLightDTO(),
			LockedUntil: lock.LockedUntil,
		})
	})
}

// issueDescriptionUnlock godoc
// @id issueDescriptionUnlock
// @Summary Задачи: Разблокировка описания задачи
// @Description Разблокирует описание задачи
// @Tags Issues
// @Security ApiKeyAuth
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Success 200 "Описание успешно разблокировано"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/description-unlock [post]
func (s *Services) issueDescriptionUnlock(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	issue := apiCtx.GetIssue()
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}
	user := apiCtx.GetUser()

	res := s.DB(c).Where("issue_id = ? and user_id = ?", issue.ID, user.ID).Delete(&dao.IssueDescriptionLock{})
	if res.Error != nil {
		return EError(c, res.Error)
	}

	if res.RowsAffected < 1 {
		return EErrorDefined(c, apierrors.ErrIssueDescriptionNotLockedByUser)
	}

	return c.NoContent(http.StatusOK)
}

// issuePin godoc
// @id issuePin
// @Summary Задачи: Закрепление задачи
// @Tags Issues
// @Security ApiKeyAuth
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Success 200 "Задача успешно закреплена"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/pin [post]
func (s *Services) issuePin(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	issue := apiCtx.GetIssue()
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}

	if err := s.DB(c).Model(&dao.Issue{}).Where("id = ?", issue.ID).UpdateColumn("pinned", true).Error; err != nil {
		return EError(c, err)
	}
	return c.NoContent(http.StatusOK)
}

// issueUnpin godoc
// @id issueUnpin
// @Summary Задачи: Открепление задачи
// @Tags Issues
// @Security ApiKeyAuth
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Success 200 "Задача успешно откреплена"
// @Failure 400 {object} apierrors.DefinedError "Некорректные параметры запроса"
// @Failure 401 {object} apierrors.DefinedError "Необходима авторизация"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/pin [post]
func (s *Services) issueUnpin(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	issue := apiCtx.GetIssue()
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}

	if err := s.DB(c).Model(&dao.Issue{}).Where("id = ?", issue.ID).UpdateColumn("pinned", false).Error; err != nil {
		return EError(c, err)
	}
	return c.NoContent(http.StatusOK)
}

// ############# Issue Properties methods ###################

// getIssueProperties godoc
// @id getIssueProperties
// @Summary Свойства задачи: получение всех полей
// @Description Возвращает все шаблоны полей проекта с их значениями для задачи.
// Если значение не установлено, возвращается дефолтное значение для типа поля.
// @Tags IssueProperties
// @Accept json
// @Produce json
// @Security ApiKeyAuth
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Success 200 {array} dto.IssueProperty "Список свойств задачи"
// @Failure 403 {object} apierrors.DefinedError "Нет доступа к задаче"
// @Failure 404 {object} apierrors.DefinedError "Задача не найдена"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/properties/ [get]
func (s *Services) getIssueProperties(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	issue := apiCtx.GetIssue()
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}

	scope := s.policy.PropertyTemplateScope(c.Request().Context(), apiCtx)
	result, err := dao.ListIssuePropertiesDTO(s.DB(c), issue, scope)
	if err != nil {
		return EError(c, err)
	}

	return c.JSON(http.StatusOK, result)
}

// setIssueProperty godoc
// @id setIssueProperty
// @Summary Свойства задачи: установка значения
// @Description Устанавливает или обновляет значение кастомного поля для задачи.
// @Tags IssueProperties
// @Accept json
// @Produce json
// @Security ApiKeyAuth
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param templateId path string true "ID шаблона поля"
// @Param request body dto.SetIssuePropertyRequest true "Данные свойства"
// @Success 200 {object} dto.IssueProperty "Установленное свойство"
// @Success 201 {object} dto.IssueProperty "Созданное свойство"
// @Failure 400 {object} apierrors.DefinedError "Некорректные данные"
// @Failure 403 {object} apierrors.DefinedError "Нет прав на установку"
// @Failure 404 {object} apierrors.DefinedError "Задача или шаблон не найден"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/properties/{templateId}/ [post]
func (s *Services) setIssueProperty(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	// WithState обязателен: Lua-хуку BeforeIssuePropertyChange нужен статус задачи —
	// getCallParams разыменовывает *issue.State без проверки (Project/Workspace
	// fetchIssue проставляет всегда)
	issue := apiCtx.GetIssue(apicontext.WithState())
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}
	user := apiCtx.GetUser()

	templateId := c.Param("templateId")
	templateUUID, err := uuid.FromString(templateId)
	if err != nil {
		return EErrorDefined(c, apierrors.ErrPropertyTemplateNotFound)
	}

	var request dto.SetIssuePropertyRequest
	if err := c.Bind(&request); err != nil {
		return EError(c, err)
	}

	// Проверяем существование шаблона
	var template dao.ProjectPropertyTemplate
	if err := s.DB(c).Where("id = ? AND project_id = ?", templateUUID, issue.ProjectId).First(&template).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return EErrorDefined(c, apierrors.ErrPropertyTemplateNotFound)
		}
		return EError(c, err)
	}

	// Право на само поле (editor_role шаблона) - правило движка по объекту
	if err := s.policy.Authorize(c.Request().Context(), engine.ActionIssueSetProperty, apiCtx, policy.On(&template)); err != nil {
		return EError(c, err)
	}

	// Форма и семантика значения, уникальность multiselect, обязательность; на выходе -
	// строка для хранения
	valueStr, err := dao.PrepareIssuePropertyValue(template, request.Value)
	if err != nil {
		return EError(c, err)
	}

	// Для lookup-полей значение - id строки справочника: строка должна существовать
	// в справочнике шаблона и быть не архивной
	var lookupRow *dao.DictionaryRow
	if template.Type == "lookup" {
		var err error
		lookupRow, err = dao.CheckLookupValue(s.DB(c), template, valueStr)
		switch {
		case errors.Is(err, dao.ErrLookupRowNotFound):
			return EErrorDefined(c, apierrors.ErrDictionaryRowNotFound)
		case errors.Is(err, dao.ErrLookupRowArchived):
			return EErrorDefined(c, apierrors.ErrPropertyValueValidationFailed)
		case err != nil:
			return EError(c, err)
		}
	}

	// Для file-полей значение - id вложения этой же задачи (загружается обычным
	// потоком вложений задачи)
	var fileAttachment *dao.IssueAttachment
	if template.Type == "file" {
		fileAttachment, err = dao.CheckFilePropertyValue(s.DB(c), issue.ID, valueStr)
		if err != nil {
			return EError(c, err)
		}
	}

	// Для user/users-полей значение - id участников проекта
	var propertyUsers []dao.User
	if dao.IsUserPropertyType(template.Type) {
		propertyUsers, err = dao.CheckUserPropertyValue(s.DB(c), issue.ProjectId, template, valueStr)
		if err != nil {
			return EError(c, err)
		}
	}

	// Каскадная зависимость: значение должно быть допустимо при текущем значении родителя
	if err := dao.CheckDependencyValue(s.DB(c), template, issue.ID, valueStr, lookupRow); err != nil {
		if errors.Is(err, dao.ErrDependencyValueIncompatible) {
			return EErrorDefined(c, apierrors.ErrPropertyValueIncompatible)
		}
		return EError(c, err)
	}

	// Для lookup хук получает отображаемое значение строки справочника, не id;
	// для file - имя файла вложения; для user/users - имена пользователей
	hookValue := valueStr
	if lookupRow != nil {
		hookValue = lookupRow.Value
	}
	if fileAttachment != nil {
		hookValue = fileAttachment.FileName()
	}
	if len(propertyUsers) > 0 {
		hookValue = dao.UserPropertyLabel(propertyUsers)
	}
	if err := s.policy.BeforePropertyChange(c.Request().Context(), apiCtx, *issue, template, hookValue); err != nil {
		return EError(c, err)
	}

	// Проверяем существование значения
	var existingProp dao.IssueProperty
	err = s.DB(c).Where("issue_id = ? AND template_id = ?", issue.ID, templateUUID).First(&existingProp).Error

	status := http.StatusOK
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// Создаем новое значение
		existingProp = dao.IssueProperty{
			Id:          dao.GenUUID(),
			IssueId:     issue.ID,
			TemplateId:  templateUUID,
			ProjectId:   issue.ProjectId,
			WorkspaceId: issue.WorkspaceId,
			Value:       valueStr,
			CreatedById: uuid.NullUUID{UUID: user.ID, Valid: true},
			UpdatedById: uuid.NullUUID{UUID: user.ID, Valid: true},
		}

		if err := s.DB(c).Create(&existingProp).Error; err != nil {
			return EError(c, err)
		}
		status = http.StatusCreated
	} else if err != nil {
		return EError(c, err)
	} else {
		// Обновляем существующее значение
		existingProp.Value = valueStr
		existingProp.UpdatedById = uuid.NullUUID{UUID: user.ID, Valid: true}

		if err := s.DB(c).Save(&existingProp).Error; err != nil {
			return EError(c, err)
		}
	}

	// Смена значения родителя каскада: сбрасываем ставшие недопустимыми значения детей
	resetProperties, err := dao.ResetIncompatibleChildren(s.DB(c), template, issue.ID, valueStr, user.ID)
	if err != nil {
		return EError(c, err)
	}

	// Загружаем шаблон для ответа
	existingProp.Template = &template
	resp := existingProp.ToDTO()
	if resp.Type == "link" {
		resp.Value = json.RawMessage(resp.Value.(string))
	}
	if lookupRow != nil {
		resp.ValueLabel = &lookupRow.Value
	}
	if fileAttachment != nil {
		fileName := fileAttachment.FileName()
		resp.ValueLabel = &fileName
	}
	resp.ResetProperties = resetProperties

	return c.JSON(status, resp)
}

// getAvailablePropertyValues godoc
// @id getAvailablePropertyValues
// @Summary Свойства задачи: допустимые значения поля
// @Description Возвращает допустимые значения кастомного поля для задачи с учётом каскадной зависимости и текущего значения родительского поля. Для select - список options, для lookup - строки справочника с пагинацией и поиском.
// @Tags IssueProperties
// @Accept json
// @Produce json
// @Security ApiKeyAuth
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param projectId path string true "ID проекта"
// @Param issueIdOrSeq path string true "Идентификатор или последовательный номер задачи"
// @Param templateId path string true "ID шаблона поля"
// @Param offset query int false "Смещение (для lookup, по умолчанию 0)"
// @Param limit query int false "Количество строк (для lookup, по умолчанию 100, максимум 1000)"
// @Param search_query query string false "Поиск по отображаемому значению (для lookup)"
// @Success 200 {object} dto.AvailablePropertyValues "Допустимые значения поля"
// @Failure 403 {object} apierrors.DefinedError "Нет доступа к задаче"
// @Failure 404 {object} apierrors.DefinedError "Задача или шаблон не найден"
// @Router /api/auth/workspaces/{workspaceSlug}/projects/{projectId}/issues/{issueIdOrSeq}/properties/{templateId}/available-values/ [get]
func (s *Services) getAvailablePropertyValues(c echo.Context) error {
	apiCtx := apicontext.GetContext(c)
	issue := apiCtx.GetIssue()
	if apiCtx.Error() != nil {
		return EError(c, apiCtx.Error())
	}

	templateUUID, err := uuid.FromString(c.Param("templateId"))
	if err != nil {
		return EErrorDefined(c, apierrors.ErrPropertyTemplateNotFound)
	}

	// Шаблон грузим через scope видимости: скрытый по роли для пользователя
	// не существует (как в getIssueProperties)
	scope := s.policy.PropertyTemplateScope(c.Request().Context(), apiCtx)
	var template dao.ProjectPropertyTemplate
	if err := scope(s.DB(c).Where("id = ? AND project_id = ?", templateUUID, issue.ProjectId)).First(&template).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return EErrorDefined(c, apierrors.ErrPropertyTemplateNotFound)
		}
		return EError(c, err)
	}

	// Каскадное ограничение по текущему значению родителя
	var parentDisplay string
	var restricted bool
	if template.Dependency != nil {
		parentDisplay, restricted, err = dao.CurrentParentDisplay(s.DB(c), template, issue.ID)
		if err != nil {
			return EError(c, err)
		}
	}

	resp := dto.AvailablePropertyValues{Type: template.Type, Restricted: restricted}
	switch template.Type {
	case "select", "multiselect":
		resp.Options = template.Options
		if restricted && template.Dependency.Mode == types.PropertyDependencyOptionsMap {
			resp.Options = template.Dependency.OptionsMap[parentDisplay]
		}
	case "lookup":
		rows, err := s.availableLookupRows(c, template, parentDisplay, restricted)
		if err != nil {
			return EError(c, err)
		}
		resp.Rows = rows
	case "user", "users":
		users, err := s.availablePropertyUsers(c, issue.ProjectId)
		if err != nil {
			return EError(c, err)
		}
		resp.Users = users
	}

	return c.JSON(http.StatusOK, resp)
}

// availablePropertyUsers возвращает участников проекта - допустимые значения
// user/users-поля - с пагинацией и поиском по имени, фамилии, логину и почте
func (s *Services) availablePropertyUsers(c echo.Context, projectId uuid.UUID) (*dao.PaginationResponse, error) {
	offset := 0
	limit := 100
	var searchQuery string
	if err := echo.QueryParamsBinder(c).
		Int("offset", &offset).
		Int("limit", &limit).
		String("search_query", &searchQuery).
		BindError(); err != nil {
		return nil, err
	}
	if limit < 1 || limit > 1000 {
		limit = 100
	}

	query := s.DB(c).Model(&dao.User{}).
		Joins("JOIN project_members pm ON pm.member_id = users.id AND pm.project_id = ?", projectId).
		Order("users.last_name, users.first_name, users.email")
	if searchQuery != "" {
		like := "%" + searchQuery + "%"
		query = query.Where("users.first_name ILIKE ? OR users.last_name ILIKE ? OR users.username ILIKE ? OR users.email ILIKE ?", like, like, like, like)
	}

	var users []dao.User
	resp, err := dao.PaginationRequest(offset, limit, query, &users)
	if err != nil {
		return nil, err
	}

	result := make([]dto.UserLight, 0, len(users))
	for i := range users {
		result = append(result, *users[i].ToLightDTO())
	}
	resp.Result = result
	return &resp, nil
}

// availableLookupRows возвращает строки справочника lookup-поля с пагинацией,
// поиском и каскадным фильтром по атрибуту (режим row_filter)
func (s *Services) availableLookupRows(c echo.Context, template dao.ProjectPropertyTemplate, parentDisplay string, restricted bool) (*dao.PaginationResponse, error) {
	offset := 0
	limit := 100
	var searchQuery string
	if err := echo.QueryParamsBinder(c).
		Int("offset", &offset).
		Int("limit", &limit).
		String("search_query", &searchQuery).
		BindError(); err != nil {
		return nil, err
	}
	if limit < 1 || limit > 1000 {
		limit = 100
	}

	query := s.DB(c).Where("dictionary_id = ?", template.DictionaryId.UUID).
		Where("archived = false").
		Order("value, created_at")
	if searchQuery != "" {
		query = query.Where("value ILIKE ?", "%"+searchQuery+"%")
	}
	if restricted && template.Dependency.Mode == types.PropertyDependencyRowFilter {
		// Атрибут-строка равен значению родителя либо атрибут-массив содержит его
		query = query.Where("attrs -> ? @> to_jsonb(?::text)", template.Dependency.RowFilterAttr, parentDisplay)
	}

	var rows []dao.DictionaryRow
	resp, err := dao.PaginationRequest(offset, limit, query, &rows)
	if err != nil {
		return nil, err
	}

	result := make([]dto.DictionaryRow, 0, len(rows))
	for _, row := range rows {
		result = append(result, *row.ToDTO())
	}
	resp.Result = result
	return &resp, nil
}

// LinkedIssuesIds представляет собой структуру для передачи связанных задач
type LinkedIssuesIds struct {
	IssueIDs []uuid.UUID `json:"issue_ids"`
}

// SubIssuesIds представляет собой структуру для передачи идентификаторов подзадач
type SubIssuesIds struct {
	SubIssueIDs []uuid.UUID `json:"sub_issue_ids"`
}

type IssueLinkRequest struct {
	Url   string `json:"url"`
	Title string `json:"title"`
}

// formatUserName форматирует имя пользователя для CSV экспорта
func formatUserName(u dto.UserLight) string {
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if name == "" {
		return u.Email
	}
	return name
}

// formatTargetDate форматирует дату для CSV экспорта
func formatTargetDate(d *types.TargetDateTimeZ) string {
	if d == nil {
		return ""
	}
	return d.Time.Format(time.RFC3339)
}

// csvExportHeader возвращает заголовок CSV для экспорта задач
func csvExportHeader() []string {
	return []string{
		"ID",
		"Номер",
		"Название",
		"Приоритет",
		"Статус",
		"Дата начала",
		"Срок исполнения",
		"Дата завершения",
		"Дата создания",
		"Последнее изменение",
		"Автор",
		"Исполнители",
		"Наблюдатели",
		"Теги",
		"Проект",
		"Рабочее пространство",
		"Черновик",
		"Закреплено",
		"Подзадач",
		"Ссылок",
		"Вложений",
		"Связанных задач",
		"Комментариев",
		"Спринты",
	}
}

// issueToCSVRow преобразует задачу в строку CSV
func issueToCSVRow(issue *dto.IssueWithCount) []string {
	assignees := make([]string, 0, len(issue.Assignees))
	for _, a := range issue.Assignees {
		assignees = append(assignees, formatUserName(a))
	}

	watchers := make([]string, 0, len(issue.Watchers))
	for _, w := range issue.Watchers {
		watchers = append(watchers, formatUserName(w))
	}

	labels := make([]string, 0, len(issue.Labels))
	for _, l := range issue.Labels {
		labels = append(labels, l.Name)
	}

	sprints := make([]string, 0, len(issue.Sprints))
	for _, sp := range issue.Sprints {
		sprints = append(sprints, sp.Name)
	}

	stateName := ""
	if issue.State != nil {
		stateName = issue.State.Name
	}

	authorName := ""
	if issue.Author != nil {
		authorName = formatUserName(*issue.Author)
	}

	projectName := ""
	if issue.Project != nil {
		projectName = issue.Project.Name
	}

	workspaceName := ""
	if issue.Workspace != nil {
		workspaceName = issue.Workspace.Name
	}

	priority := ""
	if issue.Priority != nil {
		priority = *issue.Priority
	}

	return []string{
		issue.Id.String(),
		strconv.Itoa(issue.SequenceId),
		issue.Name,
		priority,
		stateName,
		formatTargetDate(issue.StartDate),
		formatTargetDate(issue.TargetDate),
		formatTargetDate(issue.CompletedAt),
		issue.CreatedAt.Format(time.RFC3339),
		issue.UpdatedAt.Format(time.RFC3339),
		authorName,
		strings.Join(assignees, ", "),
		strings.Join(watchers, ", "),
		strings.Join(labels, ", "),
		projectName,
		workspaceName,
		strconv.FormatBool(issue.Draft),
		strconv.FormatBool(issue.Pinned),
		strconv.Itoa(issue.SubIssuesCount),
		strconv.Itoa(issue.LinkCount),
		strconv.Itoa(issue.AttachmentCount),
		strconv.Itoa(issue.LinkedIssuesCount),
		strconv.Itoa(issue.CommentsCount),
		strings.Join(sprints, ", "),
	}
}

// issueExportLimit ограничивает размер CSV-выгрузки одним миллионом задач
const issueExportLimit = 1_000_000

// utf8BOM — маркер кодировки в начале CSV, иначе Excel открывает кириллицу кракозябрами
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// writeIssuesCSV пишет одну CSV-таблицу задач: BOM, разделитель ';',
// при propsData != nil — дополнительные колонки кастомных полей
func writeIssuesCSV(entry io.Writer, issues []*dto.IssueWithCount, propsData *exportPropertiesData) error {
	if _, err := entry.Write(utf8BOM); err != nil {
		return err
	}
	w := csv.NewWriter(entry)
	w.Comma = ';'

	header := csvExportHeader()
	if propsData != nil {
		header = append(header, propsData.header()...)
	}
	if err := w.Write(header); err != nil {
		return err
	}

	for _, issue := range issues {
		row := issueToCSVRow(issue)
		if propsData != nil {
			row = append(row, propsData.row(issue.Id)...)
		}
		if err := w.Write(row); err != nil {
			return err
		}
	}

	w.Flush()
	return w.Error()
}

// exportPropertiesData — кастомные поля для CSV-экспорта: шаблоны проектов выдачи
// задают колонки, значения разложены по задачам
type exportPropertiesData struct {
	templates []dao.ProjectPropertyTemplate
	values    map[uuid.UUID]map[uuid.UUID]string // issueId → templateId → value
}

func (d *exportPropertiesData) header() []string {
	cols := make([]string, 0, len(d.templates))
	for _, t := range d.templates {
		cols = append(cols, t.Name)
	}
	return cols
}

func (d *exportPropertiesData) row(issueId uuid.UUID) []string {
	cols := make([]string, 0, len(d.templates))
	issueValues := d.values[issueId]
	for _, t := range d.templates {
		cols = append(cols, issueValues[t.Id])
	}
	return cols
}

// loadExportProperties батчем загружает шаблоны кастомных полей всех проектов выдачи
// и значения по всем задачам выгрузки. При мультипроектном экспорте колонки объединяются:
// у задач проекта без такого шаблона ячейки остаются пустыми
func (s *Services) loadExportProperties(c echo.Context, result any) (*exportPropertiesData, error) {
	projectIds := make(map[uuid.UUID]struct{})
	var issueIds []uuid.UUID
	collect := func(issue *dto.IssueWithCount) {
		projectIds[issue.ProjectId] = struct{}{}
		issueIds = append(issueIds, issue.Id)
	}
	switch res := result.(type) {
	case dto.IssuesGroupedResponse:
		for _, group := range res.Issues {
			for _, issue := range group.Issues {
				collect(issue)
			}
		}
	case dto.IssuesSearchResponse:
		for i := range res.Issues {
			collect(&res.Issues[i])
		}
	}

	data := &exportPropertiesData{values: make(map[uuid.UUID]map[uuid.UUID]string)}
	if len(issueIds) == 0 {
		return data, nil
	}

	if err := s.DB(c).Where("project_id in ?", slices.Collect(maps.Keys(projectIds))).
		Order("project_id, sort_order, created_at").
		Find(&data.templates).Error; err != nil {
		return nil, err
	}
	if len(data.templates) == 0 {
		return data, nil
	}

	var props []dao.IssueProperty
	if err := s.DB(c).Where("issue_id in ?", issueIds).Find(&props).Error; err != nil {
		return nil, err
	}
	for _, p := range props {
		issueValues := data.values[p.IssueId]
		if issueValues == nil {
			issueValues = make(map[uuid.UUID]string)
			data.values[p.IssueId] = issueValues
		}
		issueValues[p.TemplateId] = p.Value
	}

	if err := resolveLookupExportValues(s.DB(c), data); err != nil {
		return nil, err
	}
	if err := resolveUserExportValues(s.DB(c), data); err != nil {
		return nil, err
	}
	if err := resolveFileExportValues(s.DB(c), data); err != nil {
		return nil, err
	}
	resolveDatetimeExportValues(data)
	resolveMultiselectExportValues(data)
	resolveNumberExportValues(data)
	return data, nil
}

// resolveNumberExportValues дописывает к значениям number-полей единицу измерения
// шаблона через пробел («12.5 кг») — выгрузка предназначена для чтения людьми
func resolveNumberExportValues(data *exportPropertiesData) {
	units := make(map[uuid.UUID]string)
	for _, t := range data.templates {
		if t.Type == "number" && t.Unit != "" {
			units[t.Id] = t.Unit
		}
	}
	if len(units) == 0 {
		return
	}

	for _, issueValues := range data.values {
		for templateId, value := range issueValues {
			if unit, ok := units[templateId]; ok && value != "" {
				issueValues[templateId] = value + " " + unit
			}
		}
	}
}

// resolveMultiselectExportValues разворачивает значения multiselect-полей
// (JSON-массив строк) в список через запятую — выгрузка предназначена для чтения людьми
func resolveMultiselectExportValues(data *exportPropertiesData) {
	multiTemplates := make(map[uuid.UUID]struct{})
	for _, t := range data.templates {
		if t.Type == "multiselect" {
			multiTemplates[t.Id] = struct{}{}
		}
	}
	if len(multiTemplates) == 0 {
		return
	}

	for _, issueValues := range data.values {
		for templateId, value := range issueValues {
			if _, ok := multiTemplates[templateId]; !ok || value == "" {
				continue
			}
			issueValues[templateId] = strings.Join(dao.ParseMultiselectValue(value), ", ")
		}
	}
}

// resolveDatetimeExportValues конвертирует значения datetime-полей (unix time
// в секундах) в читаемый RFC3339 (UTC) — выгрузка предназначена для чтения людьми.
// Нечисловое значение остаётся как есть (данные не теряем); date не трогаем —
// YYYY-MM-DD и так читаем
func resolveDatetimeExportValues(data *exportPropertiesData) {
	datetimeTemplates := make(map[uuid.UUID]struct{})
	for _, t := range data.templates {
		if t.Type == "datetime" {
			datetimeTemplates[t.Id] = struct{}{}
		}
	}
	if len(datetimeTemplates) == 0 {
		return
	}

	for _, issueValues := range data.values {
		for templateId, value := range issueValues {
			if _, ok := datetimeTemplates[templateId]; !ok || value == "" {
				continue
			}
			if n, err := strconv.ParseInt(value, 10, 64); err == nil {
				issueValues[templateId] = time.Unix(n, 0).UTC().Format(time.RFC3339)
			}
		}
	}
}

// resolveLookupExportValues подменяет в данных экспорта id строк справочников
// (значения lookup-полей) отображаемыми значениями строк
func resolveLookupExportValues(db *gorm.DB, data *exportPropertiesData) error {
	return resolveReferenceExportValues(db, data, "lookup", dao.ResolveDictionaryRowValues)
}

// resolveFileExportValues подменяет в данных экспорта id вложений (значения
// file-полей) именами файлов
func resolveFileExportValues(db *gorm.DB, data *exportPropertiesData) error {
	return resolveReferenceExportValues(db, data, "file", dao.ResolveAttachmentFileNames)
}

// resolveUserExportValues подменяет в данных экспорта id пользователей (значения
// user/users-полей) именами через запятую — выгрузка предназначена для чтения людьми.
// Значение с не-UUID остаётся как есть (данные не теряем)
func resolveUserExportValues(db *gorm.DB, data *exportPropertiesData) error {
	types := make(map[uuid.UUID]string)
	for _, t := range data.templates {
		if dao.IsUserPropertyType(t.Type) {
			types[t.Id] = t.Type
		}
	}
	if len(types) == 0 {
		return nil
	}

	var ids []uuid.UUID
	for _, issueValues := range data.values {
		for templateId, value := range issueValues {
			propType, ok := types[templateId]
			if !ok {
				continue
			}
			if valueIds, err := dao.UserPropertyIds(propType, value); err == nil {
				ids = append(ids, valueIds...)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}

	names, err := dao.ResolveUserNames(db, ids)
	if err != nil {
		return err
	}
	for _, issueValues := range data.values {
		for templateId, value := range issueValues {
			propType, ok := types[templateId]
			if !ok {
				continue
			}
			if valueIds, err := dao.UserPropertyIds(propType, value); err == nil && len(valueIds) > 0 {
				issueValues[templateId] = dao.JoinUserNames(valueIds, names)
			}
		}
	}
	return nil
}

// resolveReferenceExportValues подменяет в данных экспорта UUID-значения полей типа
// propType подписями из resolve (один запрос на тип) — выгрузка предназначена для
// чтения людьми. Значение без найденной подписи остаётся id (данные не теряем)
func resolveReferenceExportValues(db *gorm.DB, data *exportPropertiesData, propType string,
	resolve func(*gorm.DB, []uuid.UUID) (map[uuid.UUID]string, error)) error {
	templates := make(map[uuid.UUID]struct{})
	for _, t := range data.templates {
		if t.Type == propType {
			templates[t.Id] = struct{}{}
		}
	}
	if len(templates) == 0 {
		return nil
	}

	var ids []uuid.UUID
	for _, issueValues := range data.values {
		for templateId, value := range issueValues {
			if _, ok := templates[templateId]; !ok {
				continue
			}
			if id, err := uuid.FromString(value); err == nil {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}

	labels, err := resolve(db, ids)
	if err != nil {
		return err
	}
	for _, issueValues := range data.values {
		for templateId, value := range issueValues {
			if _, ok := templates[templateId]; !ok {
				continue
			}
			id, err := uuid.FromString(value)
			if err != nil {
				continue
			}
			if label, ok := labels[id]; ok {
				issueValues[templateId] = label
			}
		}
	}
	return nil
}

// getGroupFileName возвращает имя файла для группы в ZIP архиве
func getGroupFileName(entity any, index int) string {
	var name string
	switch e := entity.(type) {
	case string:
		// группировка по приоритету и по кастомному полю: сущность группы — значение-строка
		name = e
	case dto.UserLight:
		name = formatUserName(e)
	case *dto.UserLight:
		if e != nil {
			name = formatUserName(*e)
		}
	case dto.StateLight:
		name = e.Name
	case *dto.StateLight:
		if e != nil {
			name = e.Name
		}
	case dto.LabelLight:
		name = e.Name
	case *dto.LabelLight:
		if e != nil {
			name = e.Name
		}
	case dto.ProjectLight:
		name = e.Name
	case *dto.ProjectLight:
		if e != nil {
			name = e.Name
		}
	}

	if name == "" {
		name = fmt.Sprintf("group_%d", index+1)
	}

	// Очищаем имя от недопустимых символов для имени файла
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			return '_'
		}
		return r
	}, name)

	return name + ".csv"
}
