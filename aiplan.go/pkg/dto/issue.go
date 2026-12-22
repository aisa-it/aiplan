// Содержит структуры данных (DTO) для представления информации об issue (задачах) в системе.
// Используется для сериализации/десериализации данных, передачи между слоями приложения и хранения в базе данных.
//
// Основные возможности:
//   - Представление комментариев к issue.
//   - Описание issue с детальной информацией, включая связанные данные (ссылки, метки, файлы).
//   - Поддержка различных типов данных, таких как даты, URL, и пользовательские объекты.
//   - Представление результатов поиска issue с возможностью пагинации.
package dto

import (
	"time"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/editor"
	_ "github.com/aisa-it/aiplan/aiplan.go/pkg/editor/tiptap" // Регистрация TipTap парсера и сериализатора
	"github.com/aisa-it/aiplan/aiplan.go/pkg/types"
	"github.com/gofrs/uuid"
)

type LabelLight struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	ProjectId   uuid.UUID `json:"project"`
	Color       string    `json:"color" `
}

// IssueTypeLight - тип задачи проекта в облегченном виде
type IssueTypeLight struct {
	Id          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Color       string    `json:"color"`
	Default     bool      `json:"default"`
}

// CreateIssueTypeRequest - запрос на создание типа задачи
type CreateIssueTypeRequest struct {
	Name        string `json:"name" validate:"required,min=1,max=255"`
	Description string `json:"description,omitempty"`
	Color       string `json:"color,omitempty"`
	Default     bool   `json:"default,omitempty"`
}

// UpdateIssueTypeRequest - запрос на обновление типа задачи
type UpdateIssueTypeRequest struct {
	Name        *string `json:"name,omitempty" extensions:"x-nullable"`
	Description *string `json:"description,omitempty" extensions:"x-nullable"`
	Color       *string `json:"color,omitempty" extensions:"x-nullable"`
	Default     *bool   `json:"default,omitempty" extensions:"x-nullable"`
}

type IssueLight struct {
	Id         uuid.UUID     `json:"id"`
	Name       string        `json:"name"`
	SequenceId int           `json:"sequence_id"`
	Url        types.JsonURL `json:"url,omitempty"`
	ShortUrl   types.JsonURL `json:"short_url,omitempty"`

	StateId  uuid.UUID   `json:"state"`
	State    *StateLight `json:"state_detail" extensions:"x-nullable"`
	Priority *string     `json:"priority" extensions:"x-nullable"`

	// Тип задачи необязателен: у старых задач его нет
	IssueTypeId uuid.NullUUID   `json:"issue_type" extensions:"x-nullable"`
	IssueType   *IssueTypeLight `json:"issue_type_detail" extensions:"x-nullable"`
}

type IssueLinkLight struct {
	Id    uuid.UUID `json:"id"`
	Title string    `json:"title"`
	Url   string    `json:"url"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Issue struct {
	IssueLight

	SequenceId int `json:"sequence_id"`

	// Permissions — разрешённые текущему пользователю действия над задачей
	// ({"issue.update": true, ...}). Заполняется при получении одной задачи.
	// Действия, зависящие от объекта (правка чужого комментария), отсутствуют:
	// решаются при обращении.
	Permissions map[string]bool `json:"permissions,omitempty" extensions:"x-nullable"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	Priority *string `json:"priority" extensions:"x-nullable"`

	StartDate   *types.TargetDateTimeZ `json:"start_date" extensions:"x-nullable"`
	TargetDate  *types.TargetDateTimeZ `json:"target_date" extensions:"x-nullable"`
	CompletedAt *types.TargetDateTimeZ `json:"completed_at" extensions:"x-nullable"`

	ProjectId   uuid.UUID `json:"project"`
	WorkspaceId uuid.UUID `json:"workspace"`

	ParentId    uuid.NullUUID `json:"parent,omitempty"`
	UpdatedById uuid.NullUUID `json:"updated_by" extensions:"x-nullable"`

	DescriptionHtml     string          `json:"description_html"`
	DescriptionStripped *string         `json:"description_stripped" extensions:"x-nullable"`
	DescriptionType     int             `json:"description_type"`
	DescriptionJSON     editor.Document `json:"description_json"`
	Draft               bool            `json:"draft"`
	Pinned              bool            `json:"pinned"`
	LLMContent          bool            `json:"llm_content"`

	Parent    *IssueLight      `json:"parent_detail"  extensions:"x-nullable"`
	Workspace *WorkspaceLight  `json:"workspace_detail"  extensions:"x-nullable"`
	Project   *ProjectLight    `json:"project_detail"  extensions:"x-nullable"`
	Assignees []UserLight      `json:"assignee_details" extensions:"x-nullable"`
	Watchers  []UserLight      `json:"watcher_details" extensions:"x-nullable"`
	Labels    []LabelLight     `json:"label_details" extensions:"x-nullable"`
	Links     []IssueLinkLight `json:"issue_link"  extensions:"x-nullable"`
	Author    *UserLight       `json:"author_detail"  extensions:"x-nullable"`

	InlineAttachments []FileAsset `json:"issue_inline_attachments"`

	BlockerIssuesIDs []IssueBlockerLight `json:"blocker_issues,omitempty"`
	BlockedIssuesIDs []IssueBlockerLight `json:"blocked_issues,omitempty" `
	Sprints          []SprintLight       `json:"sprints"`

	// Учёт времени, минуты. EstimateTime: null — оценки нет, 0 — значащий ноль.
	// WorklogSum и RemainingTime считает сервер, из запроса они не читаются.
	// RemainingTime — оценка минус затрачено: отрицательный при перерасходе, null без оценки.
	EstimateTime  *int `json:"estimate_time" extensions:"x-nullable"`
	WorklogSum    int  `json:"worklog_sum"`
	RemainingTime *int `json:"remaining_time" extensions:"x-nullable"`

	SubIssuesCount    int `json:"sub_issues_count"`
	LinkCount         int `json:"link_count"`
	AttachmentCount   int `json:"attachment_count"`
	LinkedIssuesCount int `json:"linked_issues_count"`
	CommentsCount     int `json:"comments_count"`
}

type IssueCommentLight struct {
	Id              uuid.UUID     `json:"id"`
	CommentStripped string        `json:"comment_stripped"`
	CommentHtml     string        `json:"comment_html"`
	URL             types.JsonURL `json:"url"`
}
type IssueComment struct {
	IssueCommentLight

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	UpdatedById uuid.NullUUID `json:"updated_by_id,omitempty"`

	ActorId uuid.NullUUID `json:"actor_id,omitempty" extensions:"x-nullable"`

	ProjectId   uuid.UUID `json:"project_id"`
	WorkspaceId uuid.UUID `json:"workspace_id"`
	IssueId     uuid.UUID `json:"issue_id"`

	ReplyToCommentId uuid.NullUUID `json:"reply_to_comment_id" extensions:"x-nullable"`
	OriginalComment  *IssueComment `json:"original_comment,omitempty" extensions:"x-nullable"`

	Actor *UserLight `json:"actor_detail" extensions:"x-nullable"`

	Attachments []*FileAsset `json:"comment_attachments"`

	Reactions       []*CommentReaction `json:"reactions"`
	ReactionSummary map[string]int     `json:"reaction_summary,omitempty"`
}

type IssueWithCount struct {
	Issue

	NameHighlighted string `json:"name_highlighted,omitempty"`
	DescHighlighted string `json:"desc_highlighted,omitempty"`

	// Properties - значения дополнительных параметров задачи; заполняются только
	// по запросу списка с include_properties=true (колонки таблицы)
	Properties []IssueProperty `json:"properties,omitempty"`
}

type IssueBlockerLight struct {
	Id          uuid.UUID   `json:"id"`
	BlockId     uuid.UUID   `json:"block" `
	BlockedById uuid.UUID   `json:"blocked_by" `
	Block       *IssueLight `json:"blocked_issue_detail" extensions:"x-nullable"`
	BlockedBy   *IssueLight `json:"blocker_issue_detail"  extensions:"x-nullable"`
}

type IssueSearchResult struct {
	Count  int              `json:"count"`
	Offset int              `json:"offset"`
	Limit  int              `json:"limit"`
	Issues []IssueWithCount `json:"issues"`
}

type ResponseSubIssueList struct {
	SubIssues         []Issue        `json:"sub_issues"`
	StateDistribution map[string]int `json:"state_distribution"`
}

type IssueLockResponse struct {
	Locked      bool       `json:"ok"`
	LockedBy    *UserLight `json:"locked_by,omitempty"`
	LockedUntil time.Time  `json:"locked_until"`
}

type NewIssueID struct {
	Id uuid.UUID `json:"id"`
}

// IssueProperty - значение кастомного поля для задачи
type IssueProperty struct {
	Id           uuid.UUID                 `json:"id,omitempty"`
	IssueId      uuid.UUID                 `json:"issue_id"`
	TemplateId   uuid.UUID                 `json:"template_id"`
	ProjectId    uuid.UUID                 `json:"project_id"`
	WorkspaceId  uuid.UUID                 `json:"workspace_id"`
	Name         string                    `json:"name"`
	Type         string                    `json:"type"`
	Options      []string                  `json:"options,omitempty"`
	DictionaryId uuid.NullUUID             `json:"dictionary_id,omitempty" swaggertype:"string" extensions:"x-nullable"`
	Dependency   *types.PropertyDependency `json:"dependency,omitempty" extensions:"x-nullable"`
	// UniqueValues - для multiselect: значения в списке не должны повторяться
	UniqueValues bool `json:"unique_values,omitempty"`
	// Required - поле обязательно для заполнения (пустое значение не принимается)
	Required bool `json:"required,omitempty"`
	// Unit - единица измерения для number
	Unit  string `json:"unit,omitempty"`
	Value any    `json:"value"`
	// ValueLabel - отображаемое значение для lookup-полей (Value хранит id строки справочника),
	// file-полей (Value хранит id вложения задачи, ValueLabel - имя файла) и user/users-полей
	// (Value хранит id пользователей, ValueLabel - имена через запятую)
	ValueLabel *string `json:"value_label,omitempty" extensions:"x-nullable"`
	// ResetProperties - имена зависимых полей, значения которых были сброшены
	// установкой этого значения (только в ответе установки значения)
	ResetProperties []string `json:"reset_properties,omitempty"`
}

// ProjectPropertyTemplate - шаблон кастомного поля проекта
type ProjectPropertyTemplate struct {
	Id           uuid.UUID                 `json:"id"`
	ProjectId    uuid.UUID                 `json:"project_id"`
	WorkspaceId  uuid.UUID                 `json:"workspace_id"`
	Name         string                    `json:"name"`
	Type         string                    `json:"type"`
	Options      []string                  `json:"options,omitempty"`
	DictionaryId uuid.NullUUID             `json:"dictionary_id,omitempty" swaggertype:"string" extensions:"x-nullable"`
	Dependency   *types.PropertyDependency `json:"dependency,omitempty" extensions:"x-nullable"`
	// ReaderRole/EditorRole - минимальная роль в проекте (5 гость, 10 участник,
	// 15 администратор) для просмотра и для изменения значения поля
	ReaderRole int `json:"reader_role"`
	EditorRole int `json:"editor_role"`
	// OnlyAdmin - устаревшее, для совместимости клиентов: reader_role == 15
	OnlyAdmin bool `json:"only_admin"`
	// UniqueValues - для multiselect: значения в списке не должны повторяться
	UniqueValues bool `json:"unique_values"`
	// Required - поле обязательно для заполнения
	Required bool `json:"required"`
	// Unit - единица измерения для number (у других типов пустая)
	Unit      string    `json:"unit,omitempty"`
	SortOrder int       `json:"sort_order"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CreatePropertyTemplateRequest - запрос на создание шаблона поля
type CreatePropertyTemplateRequest struct {
	Name         string                    `json:"name" validate:"required,min=1,max=255"`
	Type         string                    `json:"type" validate:"required,oneof=string boolean select multiselect link lookup date datetime number file"`
	Options      []string                  `json:"options,omitempty"`
	DictionaryId uuid.NullUUID             `json:"dictionary_id,omitempty" swaggertype:"string" extensions:"x-nullable"`
	Dependency   *types.PropertyDependency `json:"dependency,omitempty" extensions:"x-nullable"`
	// ReaderRole/EditorRole - минимальная роль (5/10/15) для просмотра и изменения
	// значения, просмотр не выше изменения; 0 - по умолчанию (5 и 5: без ограничений
	// сверх общего правила на изменение задачи)
	ReaderRole int `json:"reader_role,omitempty"`
	EditorRole int `json:"editor_role,omitempty"`
	// OnlyAdmin - устаревший шорткат: true = роли 15/15. Явно переданные роли приоритетнее
	OnlyAdmin bool `json:"only_admin"`
	// UniqueValues - для multiselect: запрет повторяющихся значений в списке
	UniqueValues bool `json:"unique_values"`
	// Required - поле обязательно для заполнения (для boolean не проверяется)
	Required bool `json:"required"`
	// Unit - единица измерения для number (у других типов сбрасывается)
	Unit      string `json:"unit,omitempty"`
	SortOrder int    `json:"sort_order"`
}

// UpdatePropertyTemplateRequest - запрос на обновление шаблона поля.
// Dependency с нулевым parent_template_id снимает зависимость
type UpdatePropertyTemplateRequest struct {
	Name         *string                   `json:"name,omitempty"`
	Type         *string                   `json:"type,omitempty"`
	Options      *[]string                 `json:"options,omitempty"`
	DictionaryId *uuid.UUID                `json:"dictionary_id,omitempty" swaggertype:"string" extensions:"x-nullable"`
	Dependency   *types.PropertyDependency `json:"dependency,omitempty" extensions:"x-nullable"`
	// ReaderRole/EditorRole - минимальная роль (5/10/15) для просмотра и изменения
	ReaderRole *int `json:"reader_role,omitempty" extensions:"x-nullable"`
	EditorRole *int `json:"editor_role,omitempty" extensions:"x-nullable"`
	// OnlyAdmin - устаревший шорткат: true = роли 15/15, false = 5/5. Явно
	// переданные роли приоритетнее
	OnlyAdmin    *bool   `json:"only_admin,omitempty"`
	UniqueValues *bool   `json:"unique_values,omitempty"`
	Required     *bool   `json:"required,omitempty" extensions:"x-nullable"`
	Unit         *string `json:"unit,omitempty" extensions:"x-nullable"`
	SortOrder    *int    `json:"sort_order,omitempty"`
}

// AvailablePropertyValues - допустимые значения кастомного поля задачи
// с учётом каскадной зависимости и текущего значения родительского поля
type AvailablePropertyValues struct {
	Type string `json:"type"`
	// Restricted - применён ли каскадный фильтр (у поля есть зависимость и родитель заполнен)
	Restricted bool `json:"restricted"`
	// Options - допустимые варианты (для типов select и multiselect)
	Options []string `json:"options,omitempty"`
	// Rows - допустимые строки справочника с пагинацией (для типа lookup)
	Rows any `json:"rows,omitempty" swaggertype:"object" extensions:"x-nullable"`
	// Users - участники проекта с пагинацией (для типов user и users)
	Users any `json:"users,omitempty" swaggertype:"object" extensions:"x-nullable"`
}

// SetIssuePropertyRequest - запрос на установку значения поля задачи
type SetIssuePropertyRequest struct {
	Value any `json:"value"`
}
