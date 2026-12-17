package cache

import (
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/dao"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dto"
	"github.com/gofrs/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"gorm.io/gorm"
)

const (
	workspaceTeamsTTL = time.Hour

	workspaceTeamsNotifyChannel = "workspace_teams_changes"
)

var (
	WorkspaceTeamsCache = workspaceTeamsCache{m: make(map[uuid.UUID]workspaceTeamsEntry)}

	workspaceTeamsLoadDuration = promauto.NewHistogram(prometheus.HistogramOpts{
		Subsystem: "cache",
		Name:      "workspace_teams_load_duration_seconds",
		Help:      "Duration of WorkspaceTeamsCache.Load including hash recompute and user cache lookups, in seconds.",
		Buckets:   []float64{0.0001, 0.0005, 0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1},
	})
)

// workspaceTeamsCache — команды пространства с составом и справочник ролей.
// БД сообщает, какая строка teams, team_members или team_roles изменилась, и кеш
// перечитывает только её. Пользователи и названия ролей у участников в кеше не
// хранятся, а подставляются при чтении.
type workspaceTeamsCache struct {
	db *gorm.DB
	rw sync.RWMutex
	m  map[uuid.UUID]workspaceTeamsEntry
}

// Записи неизменяемы: правка собирает новые срезы, поэтому читатель, взявший
// запись под RLock, обходит её без блокировки.
type workspaceTeamsEntry struct {
	expire time.Time
	teams  []dto.TeamWithMembers
	roles  []dto.TeamRole
}

// WorkspaceTeams — команды и роли пространства с хешами для ETag.
type WorkspaceTeams struct {
	Teams     []dto.TeamWithMembers
	Roles     []dto.TeamRole
	TeamsHash []byte
	RolesHash []byte
}

// InitWorkspaceTeamsCache подписывает кеш на изменения таблиц команд.
func InitWorkspaceTeamsCache(db *gorm.DB) {
	WorkspaceTeamsCache.db = db
	dao.NotifiSubscription.Subscribe(workspaceTeamsNotifyChannel, WorkspaceTeamsCache.notifyHandler)
}

func (c *workspaceTeamsCache) notifyHandler(payload string) {
	var n struct {
		Table       string    `json:"table"`
		Id          uuid.UUID `json:"id"`
		WorkspaceId uuid.UUID `json:"workspace_id"`
	}
	if err := json.Unmarshal([]byte(payload), &n); err != nil {
		slog.Error("WORKSPACE TEAMS CACHE unmarshal payload", "payload", payload, "err", err)
		return
	}

	c.rw.RLock()
	_, loaded := c.m[n.WorkspaceId]
	c.rw.RUnlock()
	if !loaded {
		// Пространство не загружено: прочитается из БД целиком при запросе.
		return
	}

	apply, err := c.reloadRow(n.Table, n.Id)
	if apply == nil && err == nil {
		return
	}

	c.rw.Lock()
	defer c.rw.Unlock()
	entry, ok := c.m[n.WorkspaceId]
	if !ok {
		return
	}
	if err != nil {
		// Строку не перечитали — пространство перечитается из БД целиком.
		slog.Error("WORKSPACE TEAMS CACHE reload row", "payload", payload, "err", err)
		delete(c.m, n.WorkspaceId)
		return
	}
	apply(&entry)
	c.m[n.WorkspaceId] = entry
}

// reloadRow перечитывает изменённую строку и возвращает правку записи кеша.
// Для чужой таблицы правки нет.
func (c *workspaceTeamsCache) reloadRow(table string, id uuid.UUID) (func(*workspaceTeamsEntry), error) {
	switch table {
	case "teams":
		var t dao.Team
		found, err := c.find(&t, id)
		return func(e *workspaceTeamsEntry) { e.teams = applyTeam(e.teams, id, found, t.ToDTO()) }, err
	case "team_members":
		var m dao.TeamMember
		found, err := c.find(&m, id)
		return func(e *workspaceTeamsEntry) { e.teams = applyTeamMember(e.teams, id, found, m.ToDTO()) }, err
	case "team_roles":
		var r dao.TeamRole
		found, err := c.find(&r, id)
		return func(e *workspaceTeamsEntry) { e.roles = applyTeamRole(e.roles, id, found, r.ToDTO()) }, err
	}
	return nil, nil
}

// find читает строку по первичному ключу; found == false — строки больше нет.
func (c *workspaceTeamsCache) find(dst any, id uuid.UUID) (bool, error) {
	err := c.db.Where("id = ?", id).First(dst).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil, err
}

func applyTeam(teams []dto.TeamWithMembers, id uuid.UUID, found bool, t *dto.Team) []dto.TeamWithMembers {
	i := slices.IndexFunc(teams, func(x dto.TeamWithMembers) bool { return x.ID == id })
	teams = slices.Clone(teams)
	switch {
	case !found && i >= 0:
		return slices.Delete(teams, i, i+1)
	case !found:
		return teams
	case i >= 0:
		teams[i].Team = *t
	default:
		teams = append(teams, dto.TeamWithMembers{Team: *t, Members: []dto.TeamMember{}})
	}
	SortTeams(teams)
	return teams
}

func applyTeamMember(teams []dto.TeamWithMembers, id uuid.UUID, found bool, m *dto.TeamMember) []dto.TeamWithMembers {
	teams = slices.Clone(teams)
	// Где участник лежит сейчас.
	for ti := range teams {
		mi := slices.IndexFunc(teams[ti].Members, func(x dto.TeamMember) bool { return x.ID == id })
		if mi < 0 {
			continue
		}
		members := slices.Clone(teams[ti].Members)
		if found && m.TeamId == teams[ti].ID {
			members[mi] = *m
			teams[ti].Members = members
			return teams
		}
		teams[ti].Members = slices.Delete(members, mi, mi+1)
		break
	}
	if !found {
		return teams
	}
	// Новый участник встаёт последним — как в порядке created_at из БД.
	if ti := slices.IndexFunc(teams, func(x dto.TeamWithMembers) bool { return x.ID == m.TeamId }); ti >= 0 {
		teams[ti].Members = append(slices.Clone(teams[ti].Members), *m)
	}
	return teams
}

func applyTeamRole(roles []dto.TeamRole, id uuid.UUID, found bool, r *dto.TeamRole) []dto.TeamRole {
	i := slices.IndexFunc(roles, func(x dto.TeamRole) bool { return x.ID == id })
	roles = slices.Clone(roles)
	switch {
	case !found && i >= 0:
		return slices.Delete(roles, i, i+1)
	case !found:
		return roles
	case i >= 0:
		roles[i] = *r
	default:
		roles = append(roles, *r)
	}
	SortTeamRoles(roles)
	return roles
}

// SortTeams упорядочивает команды по названию без учёта регистра.
func SortTeams(teams []dto.TeamWithMembers) {
	slices.SortFunc(teams, func(a, b dto.TeamWithMembers) int { return compareNames(a.Name, b.Name) })
}

// SortTeamRoles упорядочивает роли по названию без учёта регистра.
func SortTeamRoles(roles []dto.TeamRole) {
	slices.SortFunc(roles, func(a, b dto.TeamRole) int { return compareNames(a.Name, b.Name) })
}

func compareNames(a, b string) int {
	if r := strings.Compare(strings.ToLower(a), strings.ToLower(b)); r != 0 {
		return r
	}
	return strings.Compare(a, b)
}

// Load отдаёт команды и роли с подставленными пользователями и названиями ролей.
func (c *workspaceTeamsCache) Load(workspaceId uuid.UUID) (*WorkspaceTeams, bool) {
	c.rw.RLock()
	entry, ok := c.m[workspaceId]
	c.rw.RUnlock()
	if !ok || time.Now().After(entry.expire) {
		return nil, false
	}
	s := time.Now()

	rh := md5.New()
	roleById := make(map[uuid.UUID]dto.TeamRole, len(entry.roles))
	for _, r := range entry.roles {
		roleById[r.ID] = r
		fmt.Fprintf(rh, "%s:%s;", r.ID, r.Name)
	}

	h := md5.New()
	teams := make([]dto.TeamWithMembers, len(entry.teams))
	for i, t := range entry.teams {
		fmt.Fprintf(h, "%s:%s:%s:%d|", t.ID, t.Name, t.LeadId.UUID, t.UpdatedAt.UnixNano())
		if t.LeadId.Valid {
			t.Lead = loadCachedUser(h, t.LeadId.UUID)
		}
		members := make([]dto.TeamMember, len(t.Members))
		for j, m := range t.Members {
			fmt.Fprintf(h, "%s:%s;", m.MemberId, m.RoleId.UUID)
			m.Member = loadCachedUser(h, m.MemberId)
			if r, ok := roleById[m.RoleId.UUID]; ok && m.RoleId.Valid {
				m.Role = &r
			}
			members[j] = m
		}
		t.Members = members
		teams[i] = t
	}
	rolesHash := rh.Sum(nil)
	// Название роли входит и в состав команд.
	_, _ = h.Write(rolesHash)

	workspaceTeamsLoadDuration.Observe(time.Since(s).Seconds())
	return &WorkspaceTeams{
		Teams:     teams,
		Roles:     slices.Clone(entry.roles),
		TeamsHash: h.Sum(nil),
		RolesHash: rolesHash,
	}, true
}

// loadCachedUser берёт пользователя из UsersCache и добавляет его в хеш ответа.
func loadCachedUser(h hash.Hash, id uuid.UUID) *dto.UserLight {
	u, ok := UsersCache.Load(id)
	if !ok || u == nil {
		slog.Warn("USERS CACHE miss team member", "id", id)
		return nil
	}
	_, _ = h.Write(u.Hash())
	return u
}

// Store кладёт команды и роли пространства, прочитанные из БД.
func (c *workspaceTeamsCache) Store(workspaceId uuid.UUID, teams []dto.TeamWithMembers, roles []dto.TeamRole) {
	// Копия без пользователей и названий ролей: их подставляет Load.
	cleanTeams := make([]dto.TeamWithMembers, len(teams))
	for i, t := range teams {
		t.Lead = nil
		members := make([]dto.TeamMember, len(t.Members))
		for j, m := range t.Members {
			m.Member = nil
			m.Role = nil
			members[j] = m
		}
		t.Members = members
		cleanTeams[i] = t
	}
	SortTeams(cleanTeams)
	cleanRoles := slices.Clone(roles)
	SortTeamRoles(cleanRoles)

	c.rw.Lock()
	defer c.rw.Unlock()
	c.m[workspaceId] = workspaceTeamsEntry{
		expire: time.Now().Add(workspaceTeamsTTL),
		teams:  cleanTeams,
		roles:  cleanRoles,
	}
}

func (c *workspaceTeamsCache) Expire(workspaceId uuid.UUID) {
	c.rw.Lock()
	defer c.rw.Unlock()
	delete(c.m, workspaceId)
}
