// Записи работ (worklog): сколько времени пользователь потратил на задачу.
package dao

import (
	"strconv"
	"time"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/dto"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/types"
	"github.com/gofrs/uuid"
	"gorm.io/gorm"
)

// Worklog — запись потраченного на задачу времени.
type Worklog struct {
	ID          uuid.UUID     `gorm:"primaryKey;type:uuid"`
	CreatedAt   time.Time     `gorm:"not null"`
	UpdatedAt   time.Time     `gorm:"not null"`
	CreatedById uuid.NullUUID `gorm:"type:uuid" extensions:"x-nullable"`
	UpdatedById uuid.NullUUID `gorm:"type:uuid" extensions:"x-nullable"`

	WorkspaceId uuid.UUID `gorm:"type:uuid;not null;index:worklogs_workspace_project_issue_idx,priority:1"`
	ProjectId   uuid.UUID `gorm:"type:uuid;not null;index:worklogs_workspace_project_issue_idx,priority:2"`
	IssueId     uuid.UUID `gorm:"type:uuid;not null;index:worklogs_workspace_project_issue_idx,priority:3"`
	// UserId — кто работал; автор записи (CreatedById) может быть другим.
	UserId uuid.UUID `gorm:"type:uuid;not null"`

	// WorkDate — день, за который списано время: календарная дата без времени и
	// пояса, одна для всех, кто смотрит. Момент внесения записи — CreatedAt.
	WorkDate     time.Time `gorm:"type:date;not null"`
	SpentMinutes int       `gorm:"not null"`
	Comment      string    `gorm:"not null;default:''"`

	Workspace *Workspace `gorm:"foreignKey:WorkspaceId" extensions:"x-nullable"`
	Project   *Project   `gorm:"foreignKey:ProjectId" extensions:"x-nullable"`
	Issue     *Issue     `gorm:"foreignKey:IssueId" extensions:"x-nullable"`
	User      *User      `gorm:"foreignKey:UserId;references:ID;belongsTo" extensions:"x-nullable"`
	CreatedBy *User      `gorm:"foreignKey:CreatedById;references:ID;belongsTo" extensions:"x-nullable"`
	UpdatedBy *User      `gorm:"foreignKey:UpdatedById;references:ID;belongsTo" extensions:"x-nullable"`
}

func (Worklog) TableName() string { return "worklogs" }

// ActivityValue — запись в значении события истории: «минуты дата». Время и
// день идут вместе, чтобы по событию было видно, о какой записи речь.
func (w *Worklog) ActivityValue() string {
	return strconv.Itoa(w.SpentMinutes) + " " + w.WorkDate.Format(time.DateOnly)
}

// IssueWorklogExtendFields — работник в событиях о записях работ задачи.
// -migration
type IssueWorklogExtendFields struct {
	NewWorklogUser *User `json:"-" gorm:"-" field:"worklog" extensions:"x-nullable"`
	OldWorklogUser *User `json:"-" gorm:"-" field:"worklog" extensions:"x-nullable"`
}

func (w *Worklog) BeforeCreate(tx *gorm.DB) error {
	if w.ID == uuid.Nil {
		w.ID = GenUUID()
	}
	return nil
}

func (w *Worklog) ToDTO() *dto.Worklog {
	if w == nil {
		return nil
	}
	return &dto.Worklog{
		ID:           w.ID,
		WorkspaceId:  w.WorkspaceId,
		ProjectId:    w.ProjectId,
		IssueId:      w.IssueId,
		UserId:       w.UserId,
		User:         w.User.ToLightDTO(),
		WorkDate:     &types.TargetDate{Time: w.WorkDate},
		SpentMinutes: w.SpentMinutes,
		Comment:      w.Comment,
		CreatedById:  w.CreatedById,
		CreatedAt:    w.CreatedAt,
		UpdatedAt:    w.UpdatedAt,
	}
}
