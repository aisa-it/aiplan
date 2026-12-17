// Команды пространства.
package dto

import (
	"time"

	"github.com/gofrs/uuid"
)

type Team struct {
	ID          uuid.UUID     `json:"id"`
	WorkspaceId uuid.UUID     `json:"workspace_id"`
	Name        string        `json:"name"`
	LeadId      uuid.NullUUID `json:"lead_id" extensions:"x-nullable" swaggertype:"string"`
	Lead        *UserLight    `json:"lead_detail,omitempty" extensions:"x-nullable"`
	CreatedAt   time.Time     `json:"created_at"`
	UpdatedAt   time.Time     `json:"updated_at"`
}

// TeamWithMembers — команда вместе с составом.
type TeamWithMembers struct {
	Team
	Members []TeamMember `json:"members"`
}

type TeamRole struct {
	ID          uuid.UUID `json:"id"`
	WorkspaceId uuid.UUID `json:"workspace_id"`
	Name        string    `json:"name"`
}

type TeamMember struct {
	ID       uuid.UUID     `json:"id"`
	TeamId   uuid.UUID     `json:"team_id"`
	MemberId uuid.UUID     `json:"member_id"`
	Member   *UserLight    `json:"member_detail,omitempty" extensions:"x-nullable"`
	RoleId   uuid.NullUUID `json:"role_id" extensions:"x-nullable" swaggertype:"string"`
	Role     *TeamRole     `json:"role_detail,omitempty" extensions:"x-nullable"`
}
