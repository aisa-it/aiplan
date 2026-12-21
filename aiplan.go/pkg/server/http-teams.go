// Команды пространства и справочник ролей их участников: читать может любой
// участник пространства, менять — администратор или владелец.
package server

import (
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	tracker "github.com/aisa-it/aiplan/aiplan.go/pkg/activity-tracker"
	apicontext "github.com/aisa-it/aiplan/aiplan.go/pkg/api-context"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/apierrors"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/cache"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dao"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dto"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/engine"
	errStack "github.com/aisa-it/aiplan/aiplan.go/pkg/stack-error"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/types"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/utils"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const teamNameMaxLength = 100

// Чтение идёт из кеша команд пространства (cache.WorkspaceTeamsCache).
func (s *Services) addTeamRoutes(workspaceGroup *echo.Group) {
	s.workspaceRoute(workspaceGroup, http.MethodGet, "/teams/", engine.ActionWorkspaceTeamView, s.getTeamList)
	s.workspaceRoute(workspaceGroup, http.MethodPost, "/teams/", engine.ActionWorkspaceTeamManage, s.createTeam)
	s.workspaceRoute(workspaceGroup, http.MethodGet, "/teams/:teamId/", engine.ActionWorkspaceTeamView, s.getTeam)
	s.workspaceRoute(workspaceGroup, http.MethodPatch, "/teams/:teamId/", engine.ActionWorkspaceTeamManage, s.updateTeam)
	s.workspaceRoute(workspaceGroup, http.MethodDelete, "/teams/:teamId/", engine.ActionWorkspaceTeamManage, s.deleteTeam)

	s.workspaceRoute(workspaceGroup, http.MethodPost, "/teams/:teamId/members/", engine.ActionWorkspaceTeamManage, s.addTeamMember)
	s.workspaceRoute(workspaceGroup, http.MethodPatch, "/teams/:teamId/members/:memberId/", engine.ActionWorkspaceTeamManage, s.updateTeamMember)
	s.workspaceRoute(workspaceGroup, http.MethodDelete, "/teams/:teamId/members/:memberId/", engine.ActionWorkspaceTeamManage, s.deleteTeamMember)

	s.workspaceRoute(workspaceGroup, http.MethodGet, "/team-roles/", engine.ActionWorkspaceTeamView, s.getTeamRoleList)
	s.workspaceRoute(workspaceGroup, http.MethodPost, "/team-roles/", engine.ActionWorkspaceTeamManage, s.createTeamRole)
	s.workspaceRoute(workspaceGroup, http.MethodPatch, "/team-roles/:roleId/", engine.ActionWorkspaceTeamManage, s.updateTeamRole)
	s.workspaceRoute(workspaceGroup, http.MethodDelete, "/team-roles/:roleId/", engine.ActionWorkspaceTeamManage, s.deleteTeamRole)
}

// workspaceTeamsData — команды с составом и роли пространства. ETag заполнен,
// только если данные взяты из кеша.
type workspaceTeamsData struct {
	Teams     []dto.TeamWithMembers
	Roles     []dto.TeamRole
	TeamsETag string
	RolesETag string
}

func (s *Services) loadWorkspaceTeams(c echo.Context, workspaceId uuid.UUID) (*workspaceTeamsData, error) {
	if e, ok := cache.WorkspaceTeamsCache.Load(workspaceId); ok {
		return &workspaceTeamsData{
			Teams:     e.Teams,
			Roles:     e.Roles,
			TeamsETag: hex.EncodeToString(e.TeamsHash),
			RolesETag: hex.EncodeToString(e.RolesHash),
		}, nil
	}

	db := s.DB(c)
	var teams []dao.Team
	if err := db.Preload("Lead").
		Where("workspace_id = ?", workspaceId).
		Order("name").
		Find(&teams).Error; err != nil {
		return nil, err
	}
	result, err := teamsWithMembers(db, teams)
	if err != nil {
		return nil, err
	}
	var roles []dao.TeamRole
	if err := db.Where("workspace_id = ?", workspaceId).Order("name").Find(&roles).Error; err != nil {
		return nil, err
	}
	dtoRoles := utils.SliceToSlice(&roles, func(r *dao.TeamRole) dto.TeamRole { return *r.ToDTO() })
	// Порядок как у кеша, чтобы ответ не зависел от того, откуда он взят.
	cache.SortTeams(result)
	cache.SortTeamRoles(dtoRoles)

	cache.WorkspaceTeamsCache.Store(workspaceId, result, dtoRoles)
	return &workspaceTeamsData{Teams: result, Roles: dtoRoles}, nil
}

// notModified ставит ETag и сообщает, что у клиента актуальная копия.
func notModified(c echo.Context, etag string) bool {
	if etag == "" {
		return false
	}
	if c.Request().Header.Get("If-None-Match") == etag {
		return true
	}
	c.Response().Header().Set("ETag", etag)
	return false
}

type TeamRequest struct {
	Name   string        `json:"name"`
	LeadId uuid.NullUUID `json:"lead_id" swaggertype:"string" extensions:"x-nullable"` // null — без руководителя
}

type TeamMemberRequest struct {
	MemberId uuid.UUID     `json:"member_id"`                                            // ID пользователя
	RoleId   uuid.NullUUID `json:"role_id" swaggertype:"string" extensions:"x-nullable"` // null — без роли
}

type TeamRoleRequest struct {
	Name string `json:"name"`
}

// normalizeTeamName обрезает пробелы и сообщает, годится ли название.
func normalizeTeamName(name *string) bool {
	*name = strings.TrimSpace(*name)
	return *name != "" && utf8.RuneCountInString(*name) <= teamNameMaxLength
}

func pathUUID(c echo.Context, name string) (uuid.UUID, error) {
	id, err := uuid.FromString(c.Param(name))
	if err != nil {
		return uuid.Nil, apierrors.ErrInvalidID
	}
	return id, nil
}

// loadTeam ищет команду из пути в пространстве запроса.
func (s *Services) loadTeam(c echo.Context, workspaceId uuid.UUID) (*dao.Team, error) {
	id, err := pathUUID(c, "teamId")
	if err != nil {
		return nil, err
	}
	var team dao.Team
	if err := s.DB(c).Where("id = ? AND workspace_id = ?", id, workspaceId).First(&team).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apierrors.ErrTeamNotFound
		}
		return nil, err
	}
	return &team, nil
}

// findTeamRole ищет роль в пространстве. Пустая роль допустима: тогда роли нет.
func (s *Services) findTeamRole(c echo.Context, workspaceId uuid.UUID, roleId uuid.NullUUID) (*dao.TeamRole, error) {
	if !roleId.Valid {
		return nil, nil
	}
	var role dao.TeamRole
	if err := s.DB(c).Where("id = ? AND workspace_id = ?", roleId.UUID, workspaceId).First(&role).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apierrors.ErrTeamRoleNotFound
		}
		return nil, err
	}
	return &role, nil
}

// trackTeam пишет событие о командах в ленту пространства: nil вместо снимка
// «до» — создание, вместо снимка «после» — удаление. Сбой записи события запрос
// не роняет.
func (s *Services) trackTeam(c echo.Context, workspace *dao.Workspace, user *dao.User, oldSnapshot, newSnapshot tracker.SnapshotI) {
	if err := s.snapshotTracker.TrackChanges(types.LayerWorkspace, oldSnapshot, newSnapshot, workspace, user); err != nil {
		errStack.GetError(c, err)
	}
}

func respondTeam(c echo.Context, db *gorm.DB, status int, team *dao.Team) error {
	if err := db.Preload("Lead").First(team, "id = ?", team.ID).Error; err != nil {
		return EError(c, err)
	}
	return c.JSON(status, team.ToDTO())
}

func respondTeamMember(c echo.Context, db *gorm.DB, status int, member *dao.TeamMember) error {
	if err := db.Preload("Member").Preload("Role").First(member, "id = ?", member.ID).Error; err != nil {
		return EError(c, err)
	}
	return c.JSON(status, member.ToDTO())
}

// teamDBError переводит нарушение уникальности в понятную клиенту ошибку.
func teamDBError(c echo.Context, err error, duplicate apierrors.DefinedError) error {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return EErrorDefined(c, duplicate)
	}
	return EError(c, err)
}

// ############# Команды ###################

// teamsWithMembers дополняет команды составом: участники всех команд вместе
// с пользователями и ролями читаются одним запросом, в порядке добавления.
func teamsWithMembers(db *gorm.DB, teams []dao.Team) ([]dto.TeamWithMembers, error) {
	result := make([]dto.TeamWithMembers, len(teams))
	if len(teams) == 0 {
		return result, nil
	}
	index := make(map[uuid.UUID]int, len(teams))
	ids := make([]uuid.UUID, len(teams))
	for i := range teams {
		result[i] = dto.TeamWithMembers{Team: *teams[i].ToDTO(), Members: []dto.TeamMember{}}
		index[teams[i].ID] = i
		ids[i] = teams[i].ID
	}

	var members []dao.TeamMember
	if err := db.Joins("Member").Joins("Role").
		Where("team_members.team_id IN ?", ids).
		Order("team_members.created_at").
		Find(&members).Error; err != nil {
		return nil, err
	}
	for i := range members {
		// Хуки присоединённых моделей gorm не вызывает, а AfterFind строит ссылку на аватар.
		if m := members[i].Member; m != nil {
			if err := m.AfterFind(db); err != nil {
				return nil, err
			}
		}
		t := &result[index[members[i].TeamId]]
		t.Members = append(t.Members, *members[i].ToDTO())
	}
	return result, nil
}

// getTeamList godoc
// @id getTeamList
// @Summary Команды: список команд пространства
// @Description Возвращает команды пространства по названию, с руководителем и составом (участники с ролями)
// @Tags Teams
// @Security ApiKeyAuth
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Success 200 {array} dto.TeamWithMembers "Команды пространства с составом"
// @Failure 403 {object} apierrors.DefinedError "Ошибка: доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/teams/ [get]
func (s *Services) getTeamList(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	workspace := apiContext.GetWorkspace()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	data, err := s.loadWorkspaceTeams(c, workspace.ID)
	if err != nil {
		return EError(c, err)
	}
	if notModified(c, data.TeamsETag) {
		return c.NoContent(http.StatusNotModified)
	}
	return c.JSON(http.StatusOK, data.Teams)
}

// getTeam godoc
// @id getTeam
// @Summary Команды: команда с составом
// @Description Возвращает команду, её руководителя и участников с ролями
// @Tags Teams
// @Security ApiKeyAuth
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param teamId path string true "ID команды"
// @Success 200 {object} dto.TeamWithMembers "Команда с составом"
// @Failure 400 {object} apierrors.DefinedError "Некорректный ID"
// @Failure 403 {object} apierrors.DefinedError "Ошибка: доступ запрещен"
// @Failure 404 {object} apierrors.DefinedError "Команда не найдена"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/teams/{teamId}/ [get]
func (s *Services) getTeam(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	workspace := apiContext.GetWorkspace()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	teamId, err := pathUUID(c, "teamId")
	if err != nil {
		return EError(c, err)
	}
	data, err := s.loadWorkspaceTeams(c, workspace.ID)
	if err != nil {
		return EError(c, err)
	}
	i := slices.IndexFunc(data.Teams, func(t dto.TeamWithMembers) bool { return t.ID == teamId })
	if i < 0 {
		return EErrorDefined(c, apierrors.ErrTeamNotFound)
	}
	return c.JSON(http.StatusOK, data.Teams[i])
}

// createTeam godoc
// @id createTeam
// @Summary Команды: создание команды
// @Description Создаёт команду пространства. Руководитель должен быть участником пространства
// @Tags Teams
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param data body TeamRequest true "Название и руководитель"
// @Success 201 {object} dto.Team "Созданная команда"
// @Failure 400 {object} apierrors.DefinedError "Некорректные данные команды"
// @Failure 403 {object} apierrors.DefinedError "Ошибка: доступ запрещен"
// @Failure 409 {object} apierrors.DefinedError "Команда с таким названием уже есть"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/teams/ [post]
func (s *Services) createTeam(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	user := apiContext.GetUser()
	workspace := apiContext.GetWorkspace()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	var req TeamRequest
	if err := c.Bind(&req); err != nil || !normalizeTeamName(&req.Name) {
		return EErrorDefined(c, apierrors.ErrTeamBadRequest)
	}
	if req.LeadId.Valid && !dao.IsWorkspaceMember(s.DB(c), req.LeadId.UUID, workspace.ID) {
		return EErrorDefined(c, apierrors.ErrWorkspaceMemberNotFound)
	}

	userId := uuid.NullUUID{UUID: user.ID, Valid: true}
	team := dao.Team{
		WorkspaceId: workspace.ID,
		Name:        req.Name,
		LeadId:      req.LeadId,
		CreatedById: userId,
		UpdatedById: userId,
	}
	if err := s.DB(c).Create(&team).Error; err != nil {
		return teamDBError(c, err, apierrors.ErrTeamNameExists)
	}

	created := tracker.TeamToSnapshot(&team)
	s.trackTeam(c, workspace, user, nil, created)
	if team.LeadId.Valid {
		s.trackTeam(c, workspace, user, tracker.TeamToSnapshot(&team, tracker.WithoutTeamLead()), created)
	}
	return respondTeam(c, s.DB(c), http.StatusCreated, &team)
}

// updateTeam godoc
// @id updateTeam
// @Summary Команды: изменение команды
// @Description Меняет название и руководителя. Непереданные поля не меняются, lead_id: null снимает руководителя
// @Tags Teams
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param teamId path string true "ID команды"
// @Param data body TeamRequest true "Новые значения"
// @Success 200 {object} dto.Team "Изменённая команда"
// @Failure 400 {object} apierrors.DefinedError "Некорректные данные команды"
// @Failure 403 {object} apierrors.DefinedError "Ошибка: доступ запрещен"
// @Failure 404 {object} apierrors.DefinedError "Команда не найдена"
// @Failure 409 {object} apierrors.DefinedError "Команда с таким названием уже есть"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/teams/{teamId}/ [patch]
func (s *Services) updateTeam(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	user := apiContext.GetUser()
	workspace := apiContext.GetWorkspace()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	team, err := s.loadTeam(c, workspace.ID)
	if err != nil {
		return EError(c, err)
	}
	oldSnapshot := tracker.TeamToSnapshot(team)

	// Запрос накладывается на текущие значения: чего нет в теле, то не меняется.
	req := TeamRequest{Name: team.Name, LeadId: team.LeadId}
	if err := c.Bind(&req); err != nil || !normalizeTeamName(&req.Name) {
		return EErrorDefined(c, apierrors.ErrTeamBadRequest)
	}
	if req.LeadId.Valid && req.LeadId != team.LeadId && !dao.IsWorkspaceMember(s.DB(c), req.LeadId.UUID, workspace.ID) {
		return EErrorDefined(c, apierrors.ErrWorkspaceMemberNotFound)
	}

	team.Name = req.Name
	team.LeadId = req.LeadId
	team.UpdatedById = uuid.NullUUID{UUID: user.ID, Valid: true}
	if err := s.DB(c).Select("name", "lead_id", "updated_by_id", "updated_at").Updates(team).Error; err != nil {
		return teamDBError(c, err, apierrors.ErrTeamNameExists)
	}
	s.trackTeam(c, workspace, user, oldSnapshot, tracker.TeamToSnapshot(team))
	return respondTeam(c, s.DB(c), http.StatusOK, team)
}

// deleteTeam godoc
// @id deleteTeam
// @Summary Команды: удаление команды
// @Description Удаляет команду вместе с составом
// @Tags Teams
// @Security ApiKeyAuth
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param teamId path string true "ID команды"
// @Success 204 "Команда удалена"
// @Failure 400 {object} apierrors.DefinedError "Некорректный ID"
// @Failure 403 {object} apierrors.DefinedError "Ошибка: доступ запрещен"
// @Failure 404 {object} apierrors.DefinedError "Команда не найдена"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/teams/{teamId}/ [delete]
func (s *Services) deleteTeam(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	user := apiContext.GetUser()
	workspace := apiContext.GetWorkspace()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	team, err := s.loadTeam(c, workspace.ID)
	if err != nil {
		return EError(c, err)
	}
	if err := s.DB(c).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("team_id = ?", team.ID).Delete(&dao.TeamMember{}).Error; err != nil {
			return err
		}
		return tx.Delete(team).Error
	}); err != nil {
		return EError(c, err)
	}
	s.trackTeam(c, workspace, user, tracker.TeamToSnapshot(team), nil)
	return c.NoContent(http.StatusNoContent)
}

// ############# Состав команды ###################

// addTeamMember godoc
// @id addTeamMember
// @Summary Команды: добавление участника
// @Description Добавляет участника пространства в команду, роль необязательна
// @Tags Teams
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param teamId path string true "ID команды"
// @Param data body TeamMemberRequest true "Пользователь и роль"
// @Success 201 {object} dto.TeamMember "Участник команды"
// @Failure 400 {object} apierrors.DefinedError "Пользователь не участник пространства"
// @Failure 403 {object} apierrors.DefinedError "Ошибка: доступ запрещен"
// @Failure 404 {object} apierrors.DefinedError "Команда или роль не найдена"
// @Failure 409 {object} apierrors.DefinedError "Пользователь уже в команде"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/teams/{teamId}/members/ [post]
func (s *Services) addTeamMember(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	user := apiContext.GetUser()
	workspace := apiContext.GetWorkspace()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	team, err := s.loadTeam(c, workspace.ID)
	if err != nil {
		return EError(c, err)
	}

	var req TeamMemberRequest
	if err := c.Bind(&req); err != nil {
		return EError(c, err)
	}
	if !dao.IsWorkspaceMember(s.DB(c), req.MemberId, workspace.ID) {
		return EErrorDefined(c, apierrors.ErrWorkspaceMemberNotFound)
	}
	if _, err := s.findTeamRole(c, workspace.ID, req.RoleId); err != nil {
		return EError(c, err)
	}

	userId := uuid.NullUUID{UUID: user.ID, Valid: true}
	member := dao.TeamMember{
		WorkspaceId: workspace.ID,
		TeamId:      team.ID,
		MemberId:    req.MemberId,
		RoleId:      req.RoleId,
		CreatedById: userId,
		UpdatedById: userId,
	}
	if err := s.DB(c).Create(&member).Error; err != nil {
		return teamDBError(c, err, apierrors.ErrTeamMemberExists)
	}
	s.trackTeam(c, workspace, user,
		tracker.TeamToSnapshot(team, tracker.WithTeamMembers()),
		tracker.TeamToSnapshot(team, tracker.WithTeamMembers(member.MemberId)))
	return respondTeamMember(c, s.DB(c), http.StatusCreated, &member)
}

// loadTeamMember ищет участника из пути (:memberId — ID пользователя) в команде,
// вместе с его ролью.
func (s *Services) loadTeamMember(c echo.Context, teamId uuid.UUID) (*dao.TeamMember, error) {
	userId, err := pathUUID(c, "memberId")
	if err != nil {
		return nil, err
	}
	var member dao.TeamMember
	if err := s.DB(c).Joins("Role").
		Where("team_members.team_id = ? AND team_members.member_id = ?", teamId, userId).
		First(&member).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apierrors.ErrTeamMemberNotFound
		}
		return nil, err
	}
	return &member, nil
}

// updateTeamMember godoc
// @id updateTeamMember
// @Summary Команды: смена роли участника
// @Description Меняет роль участника команды, role_id: null снимает роль
// @Tags Teams
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param teamId path string true "ID команды"
// @Param memberId path string true "ID пользователя"
// @Param data body TeamMemberRequest true "Роль (member_id игнорируется)"
// @Success 200 {object} dto.TeamMember "Участник команды"
// @Failure 400 {object} apierrors.DefinedError "Некорректный ID"
// @Failure 403 {object} apierrors.DefinedError "Ошибка: доступ запрещен"
// @Failure 404 {object} apierrors.DefinedError "Команда, участник или роль не найдены"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/teams/{teamId}/members/{memberId}/ [patch]
func (s *Services) updateTeamMember(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	user := apiContext.GetUser()
	workspace := apiContext.GetWorkspace()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	team, err := s.loadTeam(c, workspace.ID)
	if err != nil {
		return EError(c, err)
	}
	member, err := s.loadTeamMember(c, team.ID)
	if err != nil {
		return EError(c, err)
	}

	oldSnapshot := tracker.TeamMemberToSnapshot(team, member)

	req := TeamMemberRequest{RoleId: member.RoleId}
	if err := c.Bind(&req); err != nil {
		return EError(c, err)
	}
	role, err := s.findTeamRole(c, workspace.ID, req.RoleId)
	if err != nil {
		return EError(c, err)
	}

	member.RoleId = req.RoleId
	member.Role = role
	member.UpdatedById = uuid.NullUUID{UUID: user.ID, Valid: true}
	if err := s.DB(c).Omit(clause.Associations).
		Select("role_id", "updated_by_id", "updated_at").Updates(member).Error; err != nil {
		return EError(c, err)
	}
	s.trackTeam(c, workspace, user, oldSnapshot, tracker.TeamMemberToSnapshot(team, member))
	return respondTeamMember(c, s.DB(c), http.StatusOK, member)
}

// deleteTeamMember godoc
// @id deleteTeamMember
// @Summary Команды: исключение участника
// @Description Убирает пользователя из команды
// @Tags Teams
// @Security ApiKeyAuth
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param teamId path string true "ID команды"
// @Param memberId path string true "ID пользователя"
// @Success 204 "Участник исключён"
// @Failure 400 {object} apierrors.DefinedError "Некорректный ID"
// @Failure 403 {object} apierrors.DefinedError "Ошибка: доступ запрещен"
// @Failure 404 {object} apierrors.DefinedError "Команда или участник не найдены"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/teams/{teamId}/members/{memberId}/ [delete]
func (s *Services) deleteTeamMember(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	user := apiContext.GetUser()
	workspace := apiContext.GetWorkspace()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	team, err := s.loadTeam(c, workspace.ID)
	if err != nil {
		return EError(c, err)
	}
	member, err := s.loadTeamMember(c, team.ID)
	if err != nil {
		return EError(c, err)
	}
	if err := s.DB(c).Delete(member).Error; err != nil {
		return EError(c, err)
	}
	s.trackTeam(c, workspace, user,
		tracker.TeamToSnapshot(team, tracker.WithTeamMembers(member.MemberId)),
		tracker.TeamToSnapshot(team, tracker.WithTeamMembers()))
	return c.NoContent(http.StatusNoContent)
}

// ############# Роли участников команд ###################

// getTeamRoleList godoc
// @id getTeamRoleList
// @Summary Команды: справочник ролей
// @Description Возвращает роли участников команд пространства по названию
// @Tags Teams
// @Security ApiKeyAuth
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Success 200 {array} dto.TeamRole "Роли"
// @Failure 403 {object} apierrors.DefinedError "Ошибка: доступ запрещен"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/team-roles/ [get]
func (s *Services) getTeamRoleList(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	workspace := apiContext.GetWorkspace()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	data, err := s.loadWorkspaceTeams(c, workspace.ID)
	if err != nil {
		return EError(c, err)
	}
	if notModified(c, data.RolesETag) {
		return c.NoContent(http.StatusNotModified)
	}
	return c.JSON(http.StatusOK, data.Roles)
}

// createTeamRole godoc
// @id createTeamRole
// @Summary Команды: создание роли
// @Description Добавляет роль в справочник ролей пространства
// @Tags Teams
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param data body TeamRoleRequest true "Название роли"
// @Success 201 {object} dto.TeamRole "Созданная роль"
// @Failure 400 {object} apierrors.DefinedError "Некорректное название"
// @Failure 403 {object} apierrors.DefinedError "Ошибка: доступ запрещен"
// @Failure 409 {object} apierrors.DefinedError "Роль с таким названием уже есть"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/team-roles/ [post]
func (s *Services) createTeamRole(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	user := apiContext.GetUser()
	workspace := apiContext.GetWorkspace()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	var req TeamRoleRequest
	if err := c.Bind(&req); err != nil || !normalizeTeamName(&req.Name) {
		return EErrorDefined(c, apierrors.ErrTeamRoleBadRequest)
	}

	userId := uuid.NullUUID{UUID: user.ID, Valid: true}
	role := dao.TeamRole{
		WorkspaceId: workspace.ID,
		Name:        req.Name,
		CreatedById: userId,
		UpdatedById: userId,
	}
	if err := s.DB(c).Create(&role).Error; err != nil {
		return teamDBError(c, err, apierrors.ErrTeamRoleNameExists)
	}
	s.trackTeam(c, workspace, user, nil, tracker.TeamRoleToSnapshot(&role))
	return c.JSON(http.StatusCreated, role.ToDTO())
}

// loadTeamRole ищет роль из пути в пространстве запроса.
func (s *Services) loadTeamRole(c echo.Context, workspaceId uuid.UUID) (*dao.TeamRole, error) {
	id, err := pathUUID(c, "roleId")
	if err != nil {
		return nil, err
	}
	var role dao.TeamRole
	if err := s.DB(c).Where("id = ? AND workspace_id = ?", id, workspaceId).First(&role).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apierrors.ErrTeamRoleNotFound
		}
		return nil, err
	}
	return &role, nil
}

// updateTeamRole godoc
// @id updateTeamRole
// @Summary Команды: переименование роли
// @Description Меняет название роли; у участников с этой ролью меняется подпись
// @Tags Teams
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param roleId path string true "ID роли"
// @Param data body TeamRoleRequest true "Новое название"
// @Success 200 {object} dto.TeamRole "Изменённая роль"
// @Failure 400 {object} apierrors.DefinedError "Некорректное название"
// @Failure 403 {object} apierrors.DefinedError "Ошибка: доступ запрещен"
// @Failure 404 {object} apierrors.DefinedError "Роль не найдена"
// @Failure 409 {object} apierrors.DefinedError "Роль с таким названием уже есть"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/team-roles/{roleId}/ [patch]
func (s *Services) updateTeamRole(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	user := apiContext.GetUser()
	workspace := apiContext.GetWorkspace()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	role, err := s.loadTeamRole(c, workspace.ID)
	if err != nil {
		return EError(c, err)
	}
	oldSnapshot := tracker.TeamRoleToSnapshot(role)

	var req TeamRoleRequest
	if err := c.Bind(&req); err != nil || !normalizeTeamName(&req.Name) {
		return EErrorDefined(c, apierrors.ErrTeamRoleBadRequest)
	}

	role.Name = req.Name
	role.UpdatedById = uuid.NullUUID{UUID: user.ID, Valid: true}
	if err := s.DB(c).Select("name", "updated_by_id", "updated_at").Updates(role).Error; err != nil {
		return teamDBError(c, err, apierrors.ErrTeamRoleNameExists)
	}
	s.trackTeam(c, workspace, user, oldSnapshot, tracker.TeamRoleToSnapshot(role))
	return c.JSON(http.StatusOK, role.ToDTO())
}

// deleteTeamRole godoc
// @id deleteTeamRole
// @Summary Команды: удаление роли
// @Description Удаляет роль из справочника; участники с этой ролью остаются в командах без роли
// @Tags Teams
// @Security ApiKeyAuth
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param roleId path string true "ID роли"
// @Success 204 "Роль удалена"
// @Failure 400 {object} apierrors.DefinedError "Некорректный ID"
// @Failure 403 {object} apierrors.DefinedError "Ошибка: доступ запрещен"
// @Failure 404 {object} apierrors.DefinedError "Роль не найдена"
// @Failure 500 {object} apierrors.DefinedError "Ошибка сервера"
// @Router /api/auth/workspaces/{workspaceSlug}/team-roles/{roleId}/ [delete]
func (s *Services) deleteTeamRole(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	user := apiContext.GetUser()
	workspace := apiContext.GetWorkspace()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	role, err := s.loadTeamRole(c, workspace.ID)
	if err != nil {
		return EError(c, err)
	}
	if err := s.DB(c).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&dao.TeamMember{}).
			Where("role_id = ?", role.ID).
			UpdateColumn("role_id", nil).Error; err != nil {
			return err
		}
		return tx.Delete(role).Error
	}); err != nil {
		return EError(c, err)
	}
	s.trackTeam(c, workspace, user, tracker.TeamRoleToSnapshot(role), nil)
	return c.NoContent(http.StatusNoContent)
}
