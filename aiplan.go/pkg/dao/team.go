// Команды пространства: команды с руководителем, справочник ролей участников
// и состав команд.
package dao

import (
	"time"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/dto"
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
