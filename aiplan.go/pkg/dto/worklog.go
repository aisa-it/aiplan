// Записи работ (worklog).
package dto

import (
	"time"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/types"
	"github.com/gofrs/uuid"
)

type Worklog struct {
	ID          uuid.UUID  `json:"id"`
	WorkspaceId uuid.UUID  `json:"workspace_id"`
	ProjectId   uuid.UUID  `json:"project_id"`
	IssueId     uuid.UUID  `json:"issue_id"`
	UserId      uuid.UUID  `json:"user_id"`
	User        *UserLight `json:"user_detail,omitempty" extensions:"x-nullable"`

	// WorkDate — день, за который списано время, "2006-01-02".
	WorkDate     *types.TargetDate `json:"work_date" swaggertype:"string"`
	SpentMinutes int               `json:"spent_minutes"`
	Comment      string            `json:"comment"`

	CreatedById uuid.NullUUID `json:"created_by_id" extensions:"x-nullable" swaggertype:"string"`
	CreatedAt   time.Time     `json:"created_at"`
	UpdatedAt   time.Time     `json:"updated_at"`
}
