// Содержит структуры данных для представления ответа поиска в упрощенном формате (lightweight). Используется для передачи данных, необходимых для отображения и базовой функциональности поиска, избегая избыточной информации из других сервисов.
//
// Основные возможности:
//   - Представление структуры данных ответа поиска с использованием упрощенных типов.
//   - Поддержка nullable полей через `*string` и `*types.TargetDate`.
//   - Использование `uuid.UUID` для идентификаторов.
//   - Интеграция с типами данных из пакета `github.com/aisa-it/aiplan/pkg/types`.
package dto

import (
	"time"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/types"
	"github.com/gofrs/uuid"
)

type SearchLightweightIssue struct {
	ID uuid.UUID `json:"id"`

	WorkspaceId uuid.UUID       `json:"workspace"`
	Workspace   *WorkspaceLight `json:"workspace_detail"`

	ProjectId  uuid.UUID     `json:"project"`
	Project    *ProjectLight `json:"project_detail"`
	SequenceId int           `json:"sequence_id"`

	Name     string  `json:"name"`
	Priority *string `json:"priority" extensions:"x-nullable"`

	StartDate   *types.TargetDateTimeZ `json:"start_date" extensions:"x-nullable" swaggertype:"string"`
	TargetDate  *types.TargetDateTimeZ `json:"target_date" extensions:"x-nullable" swaggertype:"string"`
	CompletedAt *types.TargetDateTimeZ `json:"completed_at" extensions:"x-nullable" swaggertype:"string"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	Author    *UserLight   `json:"author_detail" extensions:"x-nullable"`
	State     *StateLight  `json:"state_detail" extensions:"x-nullable"`
	Assignees []UserLight  `json:"assignee_details,omitempty"`
	Watchers  []UserLight  `json:"watcher_details,omitempty"`
	Labels    []LabelLight `json:"label_details" extensions:"x-nullable"`

	NameHighlighted string `json:"name_highlighted,omitempty"`
	DescHighlighted string `json:"desc_highlighted,omitempty"`

	// Учёт времени, минуты: оценка (null — нет), затрачено, остаток (null без оценки,
	// отрицательный при перерасходе).
	EstimateTime  *int `json:"estimate_time" extensions:"x-nullable"`
	WorklogSum    int  `json:"worklog_sum"`
	RemainingTime *int `json:"remaining_time" extensions:"x-nullable"`

	LLMContent bool `gorm:"llm_content"`
}

type PaginationMeta struct {
	Count  int `json:"count"`
	Offset int `json:"offset"`
	Limit  int `json:"limit"`
}

// IssuesGroupedResponse - ответ с группированными задачами
type IssuesGroupedResponse struct {
	PaginationMeta
	GroupBy string                 `json:"group_by"`
	Issues  []*IssuesGroupResponse `json:"issues"`
}

type IssuesLightSearchResponse struct {
	PaginationMeta
	Issues []SearchLightweightIssue `json:"issues"`
}

type IssuesSearchResponse struct {
	PaginationMeta
	Issues   []IssueWithCount `json:"issues"`
	Duration int64            `json:"duration_ms"`
}

// IssuesGroupResponse - одна группа в группированном ответе
type IssuesGroupResponse struct {
	SortId int               `json:"sort_id"`
	Entity any               `json:"entity"`
	Count  int               `json:"count"`
	Issues []*IssueWithCount `json:"issues"`
}
