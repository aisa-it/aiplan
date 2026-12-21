// Команды пространства: команды с руководителем, справочник ролей участников
// и состав команд.
package dao

import (
	"cmp"
	"time"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/dto"
	actField "github.com/aisa-it/aiplan/aiplan.go/pkg/types/activities"
	"github.com/gofrs/uuid"
	"gorm.io/gorm"
)

// Team — команда пространства.
type Team struct {
	ID          uuid.UUID     `gorm:"primaryKey;type:uuid"`
	CreatedAt   time.Time     `gorm:"not null"`
	UpdatedAt   time.Time     `gorm:"not null"`
	CreatedById uuid.NullUUID `gorm:"type:uuid" extensions:"x-nullable"`
	UpdatedById uuid.NullUUID `gorm:"type:uuid" extensions:"x-nullable"`

	WorkspaceId uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:teams_workspace_name_idx,priority:1"`
	Name        string    `gorm:"not null;uniqueIndex:teams_workspace_name_idx,priority:2"`
	// LeadId — руководитель; пусто, пока не назначен или если ушёл из пространства.
	LeadId uuid.NullUUID `gorm:"type:uuid" extensions:"x-nullable"`

	Workspace *Workspace `gorm:"foreignKey:WorkspaceId" extensions:"x-nullable"`
	Lead      *User      `gorm:"foreignKey:LeadId;references:ID;belongsTo" extensions:"x-nullable"`
	CreatedBy *User      `gorm:"foreignKey:CreatedById;references:ID;belongsTo" extensions:"x-nullable"`
	UpdatedBy *User      `gorm:"foreignKey:UpdatedById;references:ID;belongsTo" extensions:"x-nullable"`
}

func (Team) TableName() string { return "teams" }

func (t *Team) BeforeCreate(tx *gorm.DB) error {
	if t.ID == uuid.Nil {
		t.ID = GenUUID()
	}
	return nil
}

func (t Team) GetId() uuid.UUID { return t.ID }

func (t *Team) ToLightDTO() *dto.Team { return t.ToDTO() }

func (t *Team) ToDTO() *dto.Team {
	if t == nil {
		return nil
	}
	return &dto.Team{
		ID:          t.ID,
		WorkspaceId: t.WorkspaceId,
		Name:        t.Name,
		LeadId:      t.LeadId,
		Lead:        t.Lead.ToLightDTO(),
		CreatedAt:   t.CreatedAt,
		UpdatedAt:   t.UpdatedAt,
	}
}

// TeamRole — роль участника команды. Справочник пространства, пока просто
// текстовая метка без прав.
type TeamRole struct {
	ID          uuid.UUID     `gorm:"primaryKey;type:uuid"`
	CreatedAt   time.Time     `gorm:"not null"`
	UpdatedAt   time.Time     `gorm:"not null"`
	CreatedById uuid.NullUUID `gorm:"type:uuid" extensions:"x-nullable"`
	UpdatedById uuid.NullUUID `gorm:"type:uuid" extensions:"x-nullable"`

	WorkspaceId uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:team_roles_workspace_name_idx,priority:1"`
	Name        string    `gorm:"not null;uniqueIndex:team_roles_workspace_name_idx,priority:2"`

	Workspace *Workspace `gorm:"foreignKey:WorkspaceId" extensions:"x-nullable"`
	CreatedBy *User      `gorm:"foreignKey:CreatedById;references:ID;belongsTo" extensions:"x-nullable"`
	UpdatedBy *User      `gorm:"foreignKey:UpdatedById;references:ID;belongsTo" extensions:"x-nullable"`
}

func (TeamRole) TableName() string { return "team_roles" }

func (r *TeamRole) BeforeCreate(tx *gorm.DB) error {
	if r.ID == uuid.Nil {
		r.ID = GenUUID()
	}
	return nil
}

func (r TeamRole) GetId() uuid.UUID { return r.ID }

func (r *TeamRole) ToLightDTO() *dto.TeamRole { return r.ToDTO() }

func (r *TeamRole) ToDTO() *dto.TeamRole {
	if r == nil {
		return nil
	}
	return &dto.TeamRole{
		ID:          r.ID,
		WorkspaceId: r.WorkspaceId,
		Name:        r.Name,
	}
}

// TeamMember — участие пользователя в команде. Пользователь входит в команду
// не больше одного раза, в разные команды — сколько угодно.
type TeamMember struct {
	ID          uuid.UUID     `gorm:"primaryKey;type:uuid"`
	CreatedAt   time.Time     `gorm:"not null"`
	UpdatedAt   time.Time     `gorm:"not null"`
	CreatedById uuid.NullUUID `gorm:"type:uuid" extensions:"x-nullable"`
	UpdatedById uuid.NullUUID `gorm:"type:uuid" extensions:"x-nullable"`

	// WorkspaceId дублирует пространство команды: по нему чистится состав,
	// когда пользователь уходит из пространства.
	WorkspaceId uuid.UUID     `gorm:"type:uuid;not null;index:team_members_workspace_member_idx,priority:1"`
	TeamId      uuid.UUID     `gorm:"type:uuid;not null;uniqueIndex:team_members_team_member_idx,priority:1"`
	MemberId    uuid.UUID     `gorm:"type:uuid;not null;uniqueIndex:team_members_team_member_idx,priority:2;index:team_members_workspace_member_idx,priority:2"`
	RoleId      uuid.NullUUID `gorm:"type:uuid" extensions:"x-nullable"`

	Workspace *Workspace `gorm:"foreignKey:WorkspaceId" extensions:"x-nullable"`
	Team      *Team      `gorm:"foreignKey:TeamId;constraint:OnDelete:CASCADE" extensions:"x-nullable"`
	Member    *User      `gorm:"foreignKey:MemberId;references:ID;belongsTo" extensions:"x-nullable"`
	Role      *TeamRole  `gorm:"foreignKey:RoleId;constraint:OnDelete:SET NULL" extensions:"x-nullable"`
	CreatedBy *User      `gorm:"foreignKey:CreatedById;references:ID;belongsTo" extensions:"x-nullable"`
	UpdatedBy *User      `gorm:"foreignKey:UpdatedById;references:ID;belongsTo" extensions:"x-nullable"`
}

func (TeamMember) TableName() string { return "team_members" }

func (m *TeamMember) BeforeCreate(tx *gorm.DB) error {
	if m.ID == uuid.Nil {
		m.ID = GenUUID()
	}
	return nil
}

func (m *TeamMember) ToDTO() *dto.TeamMember {
	if m == nil {
		return nil
	}
	return &dto.TeamMember{
		ID:       m.ID,
		TeamId:   m.TeamId,
		MemberId: m.MemberId,
		Member:   m.Member.ToLightDTO(),
		RoleId:   m.RoleId,
		Role:     m.Role.ToDTO(),
	}
}

// RemoveUserFromWorkspaceTeams убирает пользователя из команд пространства
// и снимает его с руководства ими. Вызывается при уходе из пространства.
func RemoveUserFromWorkspaceTeams(tx *gorm.DB, workspaceId, userId uuid.UUID) error {
	if err := tx.Where("workspace_id = ? AND member_id = ?", workspaceId, userId).
		Delete(&TeamMember{}).Error; err != nil {
		return err
	}
	return tx.Model(&Team{}).
		Where("workspace_id = ? AND lead_id = ?", workspaceId, userId).
		UpdateColumn("lead_id", nil).Error
}

// TeamExtendFields — сущности событий о командах в ленте пространства.
// -migration
type TeamExtendFields struct {
	NewTeam *Team `json:"-" gorm:"-" field:"team" extensions:"x-nullable"`
	OldTeam *Team `json:"-" gorm:"-" field:"team" extensions:"x-nullable"`

	NewTeamRole *TeamRole `json:"-" gorm:"-" field:"team_role" extensions:"x-nullable"`
	OldTeamRole *TeamRole `json:"-" gorm:"-" field:"team_role" extensions:"x-nullable"`

	NewTeamLead *User `json:"-" gorm:"-" field:"team_lead" extensions:"x-nullable"`
	OldTeamLead *User `json:"-" gorm:"-" field:"team_lead" extensions:"x-nullable"`

	NewTeamMember *User `json:"-" gorm:"-" field:"team_member" extensions:"x-nullable"`
	OldTeamMember *User `json:"-" gorm:"-" field:"team_member" extensions:"x-nullable"`

	NewTeamMemberRole *User `json:"-" gorm:"-" field:"team_member_role" extensions:"x-nullable"`
	OldTeamMemberRole *User `json:"-" gorm:"-" field:"team_member_role" extensions:"x-nullable"`
}

// teamRoleSeparator отделяет роль от команды в значении события о роли участника.
const teamRoleSeparator = ": "

// TeamMemberRoleValue — значение события о роли участника: «команда: роль»,
// без роли — только команда. Идентификатор в таком событии занят пользователем,
// поэтому команда попадает в значение.
func TeamMemberRoleValue(team, role string) string {
	if role == "" {
		return team
	}
	return team + teamRoleSeparator + role
}

// TeamLeadsForActivity — руководители команды, о которой событие. Команда ищется
// по id (создание, переименование) или по названию из значения (состав, роль участника).
func TeamLeadsForActivity(tx *gorm.DB, act *ActivityEvent) ([]User, error) {
	teams := tx.Model(&Team{}).Select("lead_id").
		Where("workspace_id = ? AND lead_id IS NOT NULL", act.WorkspaceID.UUID)

	value := cmp.Or(act.NewValue, act.OldValue)
	switch act.Field {
	case actField.Team.Field, actField.TeamName.Field:
		if !act.NewIdentifier.Valid {
			return nil, nil
		}
		teams = teams.Where("id = ?", act.NewIdentifier.UUID)
	case actField.TeamMember.Field:
		teams = teams.Where("name = ?", value)
	case actField.TeamMemberRole.Field:
		teams = teams.Where("(name = ? OR starts_with(?, name || ?))", value, value, teamRoleSeparator)
	default:
		return nil, nil
	}

	var leads []User
	if err := tx.Where("id IN (?)", teams).Find(&leads).Error; err != nil {
		return nil, err
	}
	return leads, nil
}
