// Пакет dao содержит методы для взаимодействия с базой данных, отвечающей за хранение документов.
// Он предоставляет функции для создания, чтения, обновления и удаления документов, а также для выполнения операций с связанными данными, такими как редакторы, читатели и отслеживатели.
//
// Основные возможности:
//   - Создание новых документов.
//   - Получение документов по ID и другим параметрам.
//   - Обновление существующих документов.
//   - Удаление документов.
//   - Работа с связанными данными (редакторы, читатели, отслеживатели).
package dao

import (
	"fmt"
	"net/url"
	"slices"
	"time"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/dto"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/types"
	actField "github.com/aisa-it/aiplan/aiplan.go/pkg/types/activities"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/utils"
	"github.com/gofrs/uuid"
	"gorm.io/gorm"
)

// DocOrder — порядок документов среди соседей. seq_id задаётся переносом и у
// новых документов равен нулю, поэтому дальше по названию; id — чтобы порядок
// был стабильным и совпадал между списком и перенумерацией в moveDoc.
const DocOrder = "docs.seq_id ASC, docs.title ASC, docs.id ASC"

type Doc struct {
	ID uuid.UUID `gorm:"column:id;primaryKey;type:uuid" json:"id"`

	CreatedAt time.Time `json:"created_at"`
	// Note: type:text используется потому что в существующей БД это поле имеет тип text, а не uuid
	CreatedById uuid.UUID `json:"created_by" gorm:"type:uuid;index"`
	Author      *User     `json:"author_detail" gorm:"foreignKey:CreatedById;references:ID;belongsTo" extensions:"x-nullable"`

	UpdatedAt time.Time `json:"updated_at"`
	// Note: type:text используется потому что в существующей БД это поле имеет тип text, а не uuid
	UpdatedById uuid.NullUUID `json:"-" gorm:"type:uuid" extensions:"x-nullable"`
	UpdatedBy   *User         `json:"updated_by_detail" gorm:"foreignKey:UpdatedById;references:ID;belongsTo" extensions:"x-nullable"`

	Tokens types.TsVector `json:"-" gorm:"index:doc_tokens_gin,type:gin;->:false"`

	Title string `json:"title" validate:"required,max=150"`
	// Slug — адрес документа: транслит названий от корня через «/».
	// Пересчитывается при переименовании и переносе, у потомков тоже.
	Slug        string             `json:"slug" gorm:"index"`
	Content     types.RedactorHTML `json:"description"`
	LLMContent  bool               `gorm:"index;default:false"`
	EditorRole  int                `json:"editor_role" gorm:"default:10"`
	ReaderRole  int                `json:"reader_role" gorm:"default:5"`
	WorkspaceId uuid.UUID          `json:"workspace" gorm:"type:uuid;index"`
	Workspace   *Workspace         `json:"workspace_detail" gorm:"foreignKey:WorkspaceId" extensions:"x-nullable"`
	ParentDocID uuid.NullUUID      `json:"parent_doc_id"`
	SeqId       int                `json:"seq_id"`
	Draft       bool               `json:"draft"`
	ParentDoc   *Doc               `json:"parent_doc" gorm:"foreignKey:ParentDocID" extensions:"x-nullable"`

	InlineAttachments []FileAsset `json:"doc_inline_attachments" gorm:"foreignKey:DocId"`

	ChildDocs   []uuid.UUID `json:"-" gorm:"-"`
	Breadcrumbs []uuid.UUID `json:"-" gorm:"-"`

	Editors  *[]User `json:"editor_details,omitempty" gorm:"-"`
	Readers  *[]User `json:"reader_details,omitempty" gorm:"-"`
	Watchers *[]User `json:"watcher_details,omitempty" gorm:"-"`

	EditorsIDs []uuid.UUID `json:"editors" gorm:"-"`
	ReaderIDs  []uuid.UUID `json:"readers" gorm:"-"`
	WatcherIDs []uuid.UUID `json:"watchers" gorm:"-"`

	AccessRules []DocAccessRules `json:"-" gorm:"foreignKey:DocId"`

	URL      *url.URL `json:"-" gorm:"-"`
	ShortURL *url.URL `json:"-" gorm:"-"`
	// WorkspaceSlug — для короткой ссылки, когда Workspace не подгружен;
	// обработчик знает слаг пространства и без запроса.
	WorkspaceSlug string `json:"-" gorm:"-"`

	IsFavorite           bool `json:"is_favorite" gorm:"-"`
	CurrentWorkspaceRole int  `json:"-" gorm:"-"`
}

func (d *Doc) PopulateAccessFields() {
	d.EditorsIDs = []uuid.UUID{}
	d.ReaderIDs = []uuid.UUID{}
	d.WatcherIDs = []uuid.UUID{}
	editorUsers := make([]User, 0)
	readerUsers := make([]User, 0)
	watcherUsers := make([]User, 0)

	d.Editors = &editorUsers
	d.Readers = &readerUsers
	d.Watchers = &watcherUsers

	if len(d.AccessRules) == 0 {
		return
	}

	editors := make([]uuid.UUID, 0)
	readers := make([]uuid.UUID, 0)
	watchers := make([]uuid.UUID, 0)

	for _, access := range d.AccessRules {
		if access.Edit {
			editors = append(editors, access.MemberId)
			if access.Member != nil {
				editorUsers = append(editorUsers, *access.Member)
			}
		} else {
			readers = append(readers, access.MemberId)
			if access.Member != nil {
				readerUsers = append(readerUsers, *access.Member)
			}
		}

		if access.Watch {
			watchers = append(watchers, access.MemberId)
			if access.Member != nil {
				watcherUsers = append(watcherUsers, *access.Member)
			}
		}
	}

	d.EditorsIDs = editors
	d.ReaderIDs = readers
	d.WatcherIDs = watchers

	if len(editorUsers) > 0 {
		d.Editors = &editorUsers
	}
	if len(readerUsers) > 0 {
		d.Readers = &readerUsers
	}
	if len(watcherUsers) > 0 {
		d.Watchers = &watcherUsers
	}
}

// Возвращает имя таблицы, соответствующей сущности Doc. Используется для определения имени таблицы при работе с базой данных.
func (Doc) TableName() string { return "docs" }

// DocExtendFields
// -migration
type DocExtendFields struct {
	NewDoc *Doc `json:"-" gorm:"-" field:"doc" extensions:"x-nullable"`
	OldDoc *Doc `json:"-" gorm:"-" field:"doc" extensions:"x-nullable"`
}

// Возвращает идентификатор документа в виде строки.
func (d Doc) GetId() uuid.UUID {
	return d.ID
}

// Возвращает заголовок документа.
func (d Doc) GetString() string {
	return d.Title
}

// Возвращает тип сущности документа (doc). Используется для определения типа данных при работе с базой данных.
func (d Doc) GetEntityType() actField.ActivityField {
	return actField.Doc.Field
}

func (d Doc) GetWorkspaceId() uuid.UUID {
	return d.WorkspaceId
}

func (d Doc) GetDocId() uuid.UUID {
	return d.ID
}

// Функция AfterFind выполняется после успешного поиска записи в базе данных.  Она выполняет дополнительные операции, такие как обновление информации о URL,  получение итоговых данных о реакции на комментарии, и другие необходимые действия после извлечения данных из базы.
func (d *Doc) AfterFind(tx *gorm.DB) error {
	d.SetUrl()

	if userId, ok := tx.Get("member_id"); ok {
		if err := tx.Model(&DocFavorites{}).
			Select("EXISTS(?)",
				tx.Model(&DocFavorites{}).
					Select("1").
					Where("user_id = ?", userId).
					Where("doc_id = ?", d.ID),
			).
			Find(&d.IsFavorite).Error; err != nil {
			return err
		}
	}

	d.PopulateAccessFields()

	if d.UpdatedById.Valid {
		if err := tx.Where("id = ?", d.UpdatedById.UUID).First(&d.UpdatedBy).Error; err != nil {
			return err
		}
	}

	memberRole, ok := tx.Get("member_role")
	if ok {
		d.CurrentWorkspaceRole = memberRole.(int)
	} else {
		d.CurrentWorkspaceRole = 0
	}

	memberId, ok := tx.Get("member_id")
	if ok {
		q := tx.Model(&Doc{}).
			Joins("LEFT JOIN doc_access_rules dar ON dar.doc_id = docs.id").
			Select("docs.id").
			Where("docs.parent_doc_id = ?", d.ID).
			Group("docs.id")

		if d.CurrentWorkspaceRole != types.AdminRole {
			q = q.Where("docs.reader_role <= ? OR docs.editor_role <= ? OR dar.member_id = ? OR docs.created_by_id = ?",
				d.CurrentWorkspaceRole, d.CurrentWorkspaceRole, memberId, memberId)
		}
		if err := q.
			Scan(&d.ChildDocs).Error; err != nil {
			return err
		}
	}

	if _, ok := tx.Get("breadcrumbs"); ok {
		if d.ParentDocID.Valid {
			var breadcrumbs []uuid.UUID

			err := tx.Raw(`
    WITH RECURSIVE breadcrumbs AS (
        SELECT
            id, title, parent_doc_id,
            ARRAY[id] AS path
        FROM docs
        WHERE id = ?

        UNION ALL

        SELECT
            d.id, d.title, d.parent_doc_id,
            b.path || d.id
        FROM docs d
        INNER JOIN breadcrumbs b ON d.id = b.parent_doc_id
        WHERE NOT d.id = ANY(b.path)
    )
    SELECT id FROM breadcrumbs;
`, d.ID).Scan(&breadcrumbs).Error

			if err != nil {
				return err
			}

			d.Breadcrumbs = breadcrumbs
		}
		return nil
	}
	return nil
}

// Ref — фрагмент адреса документа: слаг, если он есть, иначе id.
func (d *Doc) Ref() string {
	if d.Slug != "" {
		return d.Slug
	}
	return d.ID.String()
}

func (d *Doc) SetUrl() {
	raw := fmt.Sprintf("/%s/aidoc/%s", d.WorkspaceId.String(), d.Ref())
	u, _ := url.Parse(raw)
	d.URL = Config.WebURL.URL.ResolveReference(u)

	// Короткая ссылка — адрес по слагам; нужен слаг пространства.
	wsSlug := d.WorkspaceSlug
	if d.Workspace != nil {
		wsSlug = d.Workspace.Slug
	}
	if wsSlug != "" {
		ref, _ := url.Parse(fmt.Sprintf("/%s/aidoc/%s", wsSlug, d.Ref()))
		d.ShortURL = Config.WebURL.URL.ResolveReference(ref)
	}
}

// Удаляет активность, связанную с документом перед его удалением из базы данных.  Параметр tx - это объект базы данных GORM, используемый для выполнения операций с базой данных. Функция возвращает ошибку, если при выполнении каких-либо операций с базой данных возникает ошибка.
func (d *Doc) BeforeDelete(tx *gorm.DB) error {
	var childDocs []Doc
	if err := tx.Where("workspace_id = ?", d.WorkspaceId).Where("parent_doc_id = ?", d.ID).Find(&childDocs).Error; err != nil {
		return err
	}
	for _, doc := range childDocs {
		if err := tx.Delete(&doc).Error; err != nil {
			return err
		}
	}

	tx.Where("entity_type in (?)", []types.EntityLayer{types.LayerDoc, types.LayerWorkspace}).
		Where("old_identifier = ? AND field = ?", d.ID, d.GetEntityType()).
		Model(&ActivityEvent{}).
		Update("old_identifier", nil)

	tx.Where("entity_type in (?)", []types.EntityLayer{types.LayerDoc, types.LayerWorkspace}).
		Where("new_identifier = ? AND field = ?", d.ID, d.GetEntityType()).
		Model(&ActivityEvent{}).
		Update("new_identifier", nil)

	query := tx.Where("entity_type = ?", types.LayerDoc).Where("doc_id = ?", d.ID)
	if err := CleanupActivityData(tx, query, d.ID); err != nil {
		return err
	}

	if err := tx.Unscoped().Where("doc_id = ?", d.ID).Delete(&DocFavorites{}).Error; err != nil {
		return err
	}

	if err := tx.Where("doc_id = ?", d.ID).Delete(&DocProperty{}).Error; err != nil {
		return err
	}

	if err := tx.Where("doc_id = ?", d.ID).Delete(&DocAccessRules{}).Error; err != nil {
		return err
	}

	// Delete comments, reaction
	var comments []DocComment
	if err := tx.Where("doc_id = ?", d.ID).Preload("Attachments").Find(&comments).Error; err != nil {
		return err
	}

	commentIds := make([]uuid.UUID, len(comments))
	for i := range comments {
		commentIds[i] = comments[i].Id
	}

	if err := tx.Where("comment_id in ?", commentIds).Delete(&DocCommentReaction{}).Error; err != nil {
		return err
	}

	if err := tx.Model(&DocComment{}).
		Where("doc_id = ?", d.ID).
		Update("reply_to_comment_id", nil).Error; err != nil {
		return err
	}

	if err := tx.Where("doc_id = ?", d.ID).Delete(comments).Error; err != nil {
		return err
	}

	// Remove attachments
	var attachments []DocAttachment
	if err := tx.Where("doc_id = ?", d.ID).Find(&attachments).Error; err != nil {
		return err
	}
	for _, attachment := range attachments {
		if err := tx.Delete(&attachment).Error; err != nil {
			return err
		}
	}

	// Remove inline attachments
	if len(d.InlineAttachments) == 0 {
		if err := tx.Where("doc_id = ?", d.ID).Find(&d.InlineAttachments).Error; err != nil {
			return err
		}
	}
	for _, attach := range d.InlineAttachments {
		if err := tx.Delete(&attach).Error; err != nil {
			return err
		}
	}
	return nil
}

// Преобразует структуру Doc в структуру dto.Doc для удобства использования в API.
func (d *Doc) ToDTO() *dto.Doc {
	if d == nil {
		return nil
	}

	docDTO := dto.Doc{
		DocLight:          *d.ToLightDTO(),
		CreatedAt:         d.CreatedAt,
		UpdateAt:          d.UpdatedAt,
		Content:           d.Content,
		LLMContent:        d.LLMContent,
		ParentDoc:         d.ParentDocID,
		InlineAttachments: utils.SliceToSlice(&d.InlineAttachments, func(f *FileAsset) dto.FileAsset { return *f.ToDTO() }),
		Breadcrumbs:       d.Breadcrumbs,
		Author:            d.Author.ToLightDTO(),
		UpdateBy:          d.UpdatedBy.ToLightDTO(),
		ReaderIds:         d.ReaderIDs,
		ReaderRole:        d.ReaderRole,
		EditorRole:        d.EditorRole,
		Readers:           utils.SliceToSlice(d.Readers, func(u *User) dto.UserLight { return *u.ToLightDTO() }),
		EditorIds:         d.EditorsIDs,
		Editors:           utils.SliceToSlice(d.Editors, func(u *User) dto.UserLight { return *u.ToLightDTO() }),
		WatcherIds:        d.WatcherIDs,
		Watchers:          utils.SliceToSlice(d.Watchers, func(u *User) dto.UserLight { return *u.ToLightDTO() }),
	}

	docDTO.Url = types.JsonURL{d.URL}
	docDTO.ShortUrl = types.JsonURL{d.ShortURL}

	return &docDTO
}

// Преобразует Doc в структуру DtoDocLight для удобства использования в API.  Возвращает копию Doc, содержащую только необходимые поля для представления в API.
func (d *Doc) ToLightDTO() *dto.DocLight {
	if d == nil {
		return nil
	}
	d.SetUrl()
	return &dto.DocLight{
		Id:           d.ID,
		Title:        d.Title,
		Slug:         d.Slug,
		HasChildDocs: len(d.ChildDocs) > 0,
		Draft:        &d.Draft,
		IsFavorite:   d.IsFavorite,
		Url:          types.JsonURL{d.URL},
		ShortUrl:     types.JsonURL{d.ShortURL},
	}
}

type DocComment struct {
	Id        uuid.UUID `json:"id" gorm:"column:id;primaryKey;type:uuid"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// comment_stripped text IS_NULL:NO
	CommentStripped string `json:"comment_stripped"`
	// created_by_id uuid IS_NULL:YES
	// Note: type:text используется потому что в существующей БД это поле имеет тип text, а не uuid
	CreatedById uuid.NullUUID `json:"created_by_id,omitempty" gorm:"type:uuid" extensions:"x-nullable"`
	// updated_by_id uuid IS_NULL:YES
	// Note: type:text используется потому что в существующей БД это поле имеет тип text, а не uuid
	UpdatedById uuid.NullUUID `json:"updated_by_id,omitempty" gorm:"type:uuid" extensions:"x-nullable"`
	// workspace_id uuid IS_NULL:NO
	WorkspaceId uuid.UUID `json:"workspace_id" gorm:"type:uuid"`
	// doc_id uuid IS_NULL:NO
	DocId uuid.UUID `json:"doc_id" gorm:"type:uuid"`
	// actor_id uuid IS_NULL:YES
	ActorId uuid.NullUUID `json:"actor_id,omitempty" gorm:"type:uuid;index;index:integration_doc,priority:1" extensions:"x-nullable"`
	// comment_html text IS_NULL:NO
	CommentHtml types.RedactorHTML `json:"comment_html"`
	// comment_json jsonb IS_NULL:NO
	CommentType      int           `json:"comment_type" gorm:"default:1"`
	IntegrationMeta  string        `json:"-" gorm:"index:integration_doc,priority:2"`
	ReplyToCommentId uuid.NullUUID `json:"reply_to_comment_id"`
	OriginalComment  *DocComment   `json:"original_comment,omitempty" gorm:"foreignKey:ReplyToCommentId" extensions:"x-nullable"`

	Workspace *Workspace `json:"-" gorm:"foreignKey:WorkspaceId" extensions:"x-nullable"`
	Doc       *Doc       `json:"-" gorm:"foreignKey:DocId" extensions:"x-nullable"`
	Actor     *User      `json:"actor_detail" gorm:"foreignKey:ActorId" extensions:"x-nullable"`
	CreatedBy *User      `json:"created_by_detail" gorm:"foreignKey:CreatedById;references:ID;belongsTo" extensions:"x-nullable"`
	UpdatedBy *User      `json:"updated_by_detail" gorm:"foreignKey:UpdatedById;references:ID;belongsTo" extensions:"x-nullable"`

	Attachments []FileAsset `json:"comment_attachments" gorm:"foreignKey:DocCommentId"`

	Reactions       []DocCommentReaction `json:"reactions" gorm:"foreignKey:CommentId"`
	ReactionSummary map[string]int       `json:"reaction_summary,omitempty" gorm:"-"`
	URL             *url.URL             `json:"-" gorm:"-"`
}

// Возвращает имя таблицы, соответствующей сущности Doc. Используется для определения имени таблицы при работе с базой данных.
func (DocComment) TableName() string { return "doc_comments" }

// DocCommentExtendFields
// -migration
type DocCommentExtendFields struct {
	NewDocComment *DocComment `json:"-" gorm:"-" field:"comment::doc" extensions:"x-nullable"`
}

// Возвращает идентификатор документа в виде строки.
func (dc DocComment) GetId() uuid.UUID {
	return dc.Id
}

// Возвращает заголовок документа.
func (dc DocComment) GetString() string {
	return dc.CommentHtml.String()
}

// Возвращает тип сущности Doc (doc). Используется для представления сущности Doc в API.
func (dс DocComment) GetEntityType() actField.ActivityField {
	return actField.Comment.Field
}

func (dc DocComment) GetWorkspaceId() uuid.UUID {
	return dc.WorkspaceId
}

func (dc DocComment) GetDocId() uuid.UUID {
	return dc.DocId
}

func (dc DocComment) GetRedactorHtml() types.RedactorHTML {
	return dc.CommentHtml
}

// Выполняет дополнительные операции после успешного поиска записи в базе данных. В частности, обновляет информацию об URL, получает итоги реакции на комментарии и другие необходимые действия после извлечения данных из базы.
func (dc *DocComment) AfterFind(tx *gorm.DB) error {
	raw := fmt.Sprintf("/api/auth/workspaces/%s/doc/%s/comments/%s/", dc.WorkspaceId.String(), dc.DocId.String(), dc.Id)
	u, _ := url.Parse(raw)
	dc.URL = Config.WebURL.URL.ResolveReference(u)

	reactionCounts := make(map[string]int)
	for _, reaction := range dc.Reactions {
		reactionCounts[reaction.Reaction]++
	}
	dc.ReactionSummary = reactionCounts
	return nil
}

// Удаляет активность, связанную с документом перед его удалением из базы данных.
//
// Параметры:
//   - tx: объект базы данных GORM, используемый для выполнения операций с базой данных.
//
// Возвращает:
//   - error: ошибка, если при выполнении каких-либо операций с базой данных возникает ошибка.
func (dc *DocComment) BeforeDelete(tx *gorm.DB) error {
	tx.
		Where("entity_type = ?", types.LayerDoc).
		Where("new_identifier = ? AND verb = ? AND field = ?", dc.Id, actField.VerbCreated, actField.Comment.Field.String()).
		Model(&ActivityEvent{}).
		Update("new_identifier", nil)

	query := tx.
		Where("entity_type = ?", types.LayerDoc).
		Where("new_identifier = ? or old_identifier = ? ", dc.Id, dc.Id)

	if err := CleanupActivityData(tx, query, dc.DocId); err != nil {
		return err
	}

	for _, attach := range dc.Attachments {
		if err := tx.Delete(&attach).Error; err != nil {
			return err
		}
	}

	if err := tx.Where("comment_id = ?", dc.Id).Delete(&DocCommentReaction{}).Error; err != nil {
		return err
	}

	if err := tx.Model(&DocComment{}).Where("reply_to_comment_id = ?", dc.Id).Update("reply_to_comment_id", nil).Error; err != nil {
		return err
	}
	return nil
}
func (dc *DocComment) ToLightDTO() *dto.DocCommentLight {
	if dc == nil {
		return nil
	}

	return &dto.DocCommentLight{
		Id:              dc.Id,
		CommentStripped: dc.CommentStripped,
		CommentHtml:     dc.CommentHtml,
		URL:             types.JsonURL{dc.URL},
	}
}

// Преобразует структуру Doc в структуру dto.DocComment для удобства использования в API.  Принимает структуру Doc в качестве аргумента и возвращает указатель на структуру dto.DocComment, содержащую преобразованные данные.
func (dc *DocComment) ToDTO() *dto.DocComment {
	if dc == nil {
		return nil
	}

	comment := dto.DocComment{
		DocCommentLight: *dc.ToLightDTO(),
		CreatedAt:       dc.CreatedAt,
		UpdatedAt:       dc.UpdatedAt,

		UpdatedById: dc.UpdatedById,
		Actor:       dc.Actor.ToLightDTO(),

		CommentType:     dc.CommentType,
		Attachments:     utils.SliceToSlice(&dc.Attachments, func(fa *FileAsset) dto.FileAsset { return *fa.ToDTO() }),
		Reactions:       utils.SliceToSlice(&dc.Reactions, func(cr *DocCommentReaction) *dto.CommentReaction { return cr.ToDTO() }),
		ReactionSummary: dc.ReactionSummary,
	}

	if dc.ReplyToCommentId.Valid {
		if dc.OriginalComment != nil {
			dc.OriginalComment.ReplyToCommentId = uuid.NullUUID{
				UUID:  uuid.UUID{},
				Valid: false,
			}
			dc.OriginalComment.OriginalComment = nil
			comment.OriginalComment = dc.OriginalComment.ToDTO()
		}
	}

	return &comment
}

type DocCommentReaction struct {
	Id        uuid.UUID `json:"id" gorm:"column:id;primaryKey;type:uuid"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// Note: type:text используется потому что в существующей БД это поле имеет тип text, а не uuid
	UserId    uuid.UUID `json:"user_id" gorm:"type:uuid"`
	CommentId uuid.UUID `json:"comment_id" gorm:"type:uuid"`
	Reaction  string    `json:"reaction"`

	User    *User       `json:"-" gorm:"foreignKey:UserId" extensions:"x-nullable"`
	Comment *DocComment `json:"-" gorm:"foreignKey:CommentId" extensions:"x-nullable"`
}

// Преобразует структуру Doc в структуру dto.CommeantReacation для удобства использования в API.
//
// Параметры:
//   - None
//
// Возвращает:
//   - dto.CommeantReacation: структура, содержащая преобразованные данные.
func (dcr *DocCommentReaction) ToDTO() *dto.CommentReaction {
	if dcr == nil {
		return nil
	}
	return &dto.CommentReaction{
		Id:        dcr.Id,
		CreatedAt: dcr.CreatedAt,
		UpdatedAt: dcr.UpdatedAt,
		CommentId: dcr.CommentId,
		UserId:    dcr.UserId,
		Reaction:  dcr.Reaction,
	}
}

// Возвращает имя таблицы, соответствующей сущности Doc. Используется для определения имени таблицы при работе с базой данных.
func (DocCommentReaction) TableName() string { return "doc_comment_reactions" }

type DocEntityI interface {
	WorkspaceEntityI
	GetDocId() uuid.UUID
}

// DocActivityExtendFields
// -migration
type DocActivityExtendFields struct {
	DocCommentExtendFields
	DocExtendFields
	DocAttachmentExtendFields
	DocMemberExtendFields
}

type DocAttachment struct {
	// created_at timestamp with time zone IS_NULL:NO
	CreatedAt time.Time `json:"created_at"`
	// updated_at timestamp with time zone IS_NULL:NO
	UpdatedAt time.Time `json:"updated_at"`
	// id uuid IS_NULL:NO
	Id uuid.UUID `json:"id" gorm:"primaryKey;type:uuid"`
	// asset character varying IS_NULL:NO
	AssetId uuid.UUID `json:"asset" gorm:"type:uuid"`
	// created_by_id uuid IS_NULL:YES
	// Note: type:text используется потому что в существующей БД это поле имеет тип text, а не uuid
	CreatedById uuid.NullUUID `json:"created_by_id,omitempty" gorm:"type:uuid" extensions:"x-nullable"`
	// doc_id uuid IS_NULL:NO
	DocId uuid.UUID `json:"doc" gorm:"index;type:uuid"`
	// updated_by_id uuid IS_NULL:YES
	// Note: type:text используется потому что в существующей БД это поле имеет тип text, а не uuid
	UpdatedById uuid.NullUUID `json:"updated_by_id,omitempty" gorm:"type:uuid" extensions:"x-nullable"`
	// workspace_id uuid IS_NULL:NO
	WorkspaceId uuid.UUID `json:"workspace" gorm:"type:uuid"`

	Workspace *Workspace `json:"-" gorm:"foreignKey:WorkspaceId" extensions:"x-nullable"`
	Asset     *FileAsset `json:"file_details" gorm:"foreignKey:AssetId" extensions:"x-nullable"`
	CreatedBy *User      `json:"created_by_detail" gorm:"foreignKey:CreatedById;references:ID;belongsTo" extensions:"x-nullable"`
	UpdatedBy *User      `json:"updated_by_detail" gorm:"foreignKey:UpdatedById;references:ID;belongsTo" extensions:"x-nullable"`
}

// Возвращает имя таблицы, соответствующей сущности Doc. Используется для определения имени таблицы при работе с базой данных.
func (DocAttachment) TableName() string { return "doc_attachments" }

// DocAttachmentExtendFields
// -migration
type DocAttachmentExtendFields struct {
	NewDocAttachment *DocAttachment `json:"-" gorm:"-" field:"attachment::doc" extensions:"x-nullable"`
	OldDocAttachment *DocAttachment `json:"-" gorm:"-" field:"attachment::doc" extensions:"x-nullable"`
}

// GetId возвращает идентификатор документа в виде строки.
//
// Парамметры:
//   - Нет
//
// Возвращает:
//   - string: идентификатор документа в виде строки.
func (da DocAttachment) GetId() uuid.UUID {
	return da.Id
}

// Возвращает заголовок документа.
func (da DocAttachment) GetString() string {
	if da.Asset != nil {
		return da.Asset.Name
	}
	return da.GetEntityType().String()
}

// Возвращает тип сущности Doc (doc). Используется для представления сущности Doc в API.
func (da DocAttachment) GetEntityType() actField.ActivityField {
	return actField.Attachment.Field
}

func (da DocAttachment) GetWorkspaceId() uuid.UUID {
	return da.WorkspaceId
}

func (da DocAttachment) GetDocId() uuid.UUID {
	return da.DocId
}

// Преобразует структуру Doc в структуру dto.Attachment для удобства передачи данных в API.
//
// Параметры:
//   - Нет
//
// Возвращает:
//   - dto.Attachment: структура, содержащая преобразованные данные Doc.
func (da *DocAttachment) ToLightDTO() *dto.Attachment {
	if da == nil {
		return nil
	}
	return &dto.Attachment{
		Id:        da.Id,
		CreatedAt: da.CreatedAt,
		Asset:     da.Asset.ToDTO(),
	}
}

// Удаляет активность, связанную с документом перед его удалением из базы данных.
//
// Параметры:
//   - tx: объект базы данных GORM, используемый для выполнения операций с базой данных.
//
// Возвращает:
//   - error: ошибка, если при выполнении каких-либо операций с базой данных возникает ошибка.
func (attachment *DocAttachment) BeforeDelete(tx *gorm.DB) error {
	tx.Where("entity_type = ?", types.LayerDoc).
		Where("new_identifier = ? AND verb = ? AND field = ?", attachment.Id, actField.VerbCreated, actField.Attachment.Field.String()).
		Model(&ActivityEvent{}).
		Update("new_identifier", nil)
	return nil
}

func (a *DocAttachment) AfterFind(tx *gorm.DB) error {
	if err := tx.Where("id = ?", a.AssetId).First(&a.Asset).Error; err != nil {
		return err
	}
	return nil
}

// Удаляет активность, связанную с документом перед его удалением из базы данных.
//
// Параметры:
//   - tx: объект базы данных GORM, используемый для выполнения операций с базой данных.
//
// Возвращает:
//   - error: ошибка, если при выполнении каких-либо операций с базой данных возникает ошибка.
func (attachment *DocAttachment) AfterDelete(tx *gorm.DB) error {
	if attachment.Asset == nil {
		if err := tx.Where("id = ?", &attachment.AssetId).First(&attachment.Asset).Error; err != nil {
			if err == gorm.ErrRecordNotFound {
				return nil
			}
			return err
		}
	}

	// Check if this asset used in another attachment
	if attachment.Asset != nil {
		del, err := attachment.Asset.CanBeDeleted(tx)
		if err != nil {
			return err
		}

		if del && !attachment.Asset.Id.IsNil() {
			return tx.Delete(attachment.Asset).Error
		}
	}
	return nil
}

type DocAccessRules struct {
	Id        uuid.UUID `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	MemberId    uuid.UUID     `json:"editor_id" gorm:"uniqueIndex:doc_member_idx,priority:2"`
	CreatedById uuid.UUID     `json:"created_by_id,omitempty" extensions:"x-nullable"`
	DocId       uuid.UUID     `json:"doc_id" gorm:"index;uniqueIndex:doc_member_idx,priority:1"`
	UpdatedById uuid.NullUUID `json:"updated_by_id,omitempty" extensions:"x-nullable"`
	WorkspaceId uuid.UUID     `json:"workspace_id" gorm:"type:uuid"`

	Edit  bool `json:"edit"`
	Watch bool `json:"watch"`

	Workspace *Workspace `gorm:"foreignKey:WorkspaceId" extensions:"x-nullable"`
	Doc       *Doc       `gorm:"foreignKey:DocId" extensions:"x-nullable"`
	Member    *User      `gorm:"foreignKey:MemberId" extensions:"x-nullable"`
}

// Возвращает имя таблицы, соответствующей сущности Doc. Используется для определения имени таблицы при работе с базой данных.
func (DocAccessRules) TableName() string { return "doc_access_rules" }

func (dar DocAccessRules) GetWorkspaceId() uuid.UUID {
	return dar.WorkspaceId
}

// DocMemberExtendFields
// -migration
type DocMemberExtendFields struct {
	NewDocWatcher *User `json:"-" gorm:"-" field:"watchers::doc" extensions:"x-nullable"`
	OldDocWatcher *User `json:"-" gorm:"-" field:"watchers::doc" extensions:"x-nullable"`

	NewDocReader *User `json:"-" gorm:"-" field:"readers" extensions:"x-nullable"`
	OldDocReader *User `json:"-" gorm:"-" field:"readers" extensions:"x-nullable"`

	NewDocEditor *User `json:"-" gorm:"-" field:"editors" extensions:"x-nullable"`
	OldDocEditor *User `json:"-" gorm:"-" field:"editors" extensions:"x-nullable"`
}

type DocFavorites struct {
	// id uuid IS_NULL:NO
	Id uuid.UUID `json:"id" gorm:"type:uuid;primaryKey"`
	// created_at timestamp with time zone IS_NULL:NO
	CreatedAt time.Time `json:"created_at"`
	// created_by_id uuid IS_NULL:YES
	CreatedById uuid.NullUUID `json:"created_by_id,omitempty" gorm:"type:uuid" extensions:"x-nullable"`
	// project_id uuid IS_NULL:NO
	DocId uuid.UUID `json:"doc_id" gorm:"type:uuid;index;uniqueIndex:doc_favorites_idx,priority:1"`
	// user_id uuid IS_NULL:NO
	UserId uuid.UUID `json:"user_id" gorm:"type:uuid;uniqueIndex:doc_favorites_idx,priority:2"`
	// workspace_id uuid IS_NULL:NO
	WorkspaceId uuid.UUID `json:"workspace_id" gorm:"type:uuid"`

	Workspace *Workspace `json:"workspace" gorm:"foreignKey:WorkspaceId" extensions:"x-nullable"`
	Doc       *Doc       `json:"Doc" gorm:"foreignKey:DocId" extensions:"x-nullable"`
	CreatedBy *User      `json:"created_by_detail" gorm:"foreignKey:CreatedById;references:ID;belongsTo" extensions:"x-nullable"`
}

// Возвращает имя таблицы, соответствующей сущности Doc. Используется для определения имени таблицы при работе с базой данных.
func (DocFavorites) TableName() string {
	return "doc_favorites"
}

// Преобразует структуру Doc в структуру dto.DocFavorites для удобства передачи данных в API.
//
// Параметры:
//   - Нет
//
// Возвращает:
//   - dto.DocFavorites: структура, содержащая преобразованные данные Doc.
func (df *DocFavorites) ToDTO() *dto.DocFavorites {
	if df == nil {
		return nil
	}

	return &dto.DocFavorites{
		Id:    df.Id,
		DocId: df.DocId,
		Doc:   df.Doc.ToLightDTO(),
	}
}

// GetDoc получает документ по ID и другим параметрам, используя базу данных GORM.
//
// Параметры:
//   - db: объект базы данных GORM для выполнения операций с базой данных.
//   - workspaceId: ID рабочего пространства, к которому относится документ.
//   - docId: ID документа, который необходимо получить.
//   - workspaceMember: информация о членстве пользователя в рабочем пространстве.
//
// Возвращает:
//   - Doc: документ, соответствующий указанному ID, или ошибка, если документ не найден или произошла другая ошибка при работе с базой данных.
func GetDoc(db *gorm.DB, workspaceId, docId uuid.UUID, workspaceMember WorkspaceMember) (Doc, error) {
	d := Doc{}
	return d, db.Set("member_id", workspaceMember.MemberId).
		Set("member_role", workspaceMember.Role).
		Where("docs.workspace_id = ?", workspaceId).
		Where("docs.reader_role <= ? OR docs.editor_role <= ? OR EXISTS (SELECT 1 FROM doc_access_rules dar WHERE dar.doc_id = docs.id AND dar.member_id = ?) OR docs.created_by_id = ?",
			workspaceMember.Role, workspaceMember.Role, workspaceMember.MemberId, workspaceMember.MemberId).
		Where("docs.id = ?", docId).
		First(&d).Error
}

// CreateDoc создает новый документ в базе данных.
//
// Параметры:
//   - db: объект базы данных GORM для выполнения операций с базой данных.
//   - doc: структура Doc, представляющая создаваемый документ.
//   - user: структура User, представляющая пользователя, создающего документ.
//
// Возвращает:
//   - error: ошибка, если при создании документа произошла ошибка, в противном случае nil.
func CreateDoc(db *gorm.DB, doc *Doc, user *User) error {
	slug, err := DocSlugForTitle(db, doc, doc.Title)
	if err != nil {
		return err
	}
	doc.Slug = slug
	if err := db.Create(&doc).Error; err != nil {
		return err
	}

	ids := append(doc.EditorsIDs, append(doc.WatcherIDs, doc.ReaderIDs...)...)
	var users []User
	if len(ids) > 0 {
		if err := db.Where("id IN (?)", ids).Find(&users).Error; err != nil {
			return err
		}
	}

	doc.ReaderIDs = getUniqueDocMemberIDs(doc.WatcherIDs, doc.ReaderIDs, doc.EditorsIDs)

	userMap := utils.SliceToMap(&users, func(u *User) uuid.UUID { return u.ID })
	newAccessRules := make([]DocAccessRules, 0, len(userMap))
	for id, u := range userMap {
		newAccessRules = append(newAccessRules, DocAccessRules{
			Id: GenUUID(),

			MemberId:    u.ID,
			CreatedById: user.ID,
			DocId:       doc.ID,
			UpdatedById: uuid.NullUUID{},
			WorkspaceId: doc.WorkspaceId,
			Edit:        slices.Contains(doc.EditorsIDs, id),
			Watch:       slices.Contains(doc.WatcherIDs, id),
		})
	}

	if err := db.CreateInBatches(&newAccessRules, 10).Error; err != nil {
		return err
	}

	doc.Editors = utils.ToPtr(utils.SliceToSlice(&doc.EditorsIDs, func(s *uuid.UUID) User { return userMap[*s] }))
	doc.Watchers = utils.ToPtr(utils.SliceToSlice(&doc.WatcherIDs, func(s *uuid.UUID) User { return userMap[*s] }))
	doc.Readers = utils.ToPtr(utils.SliceToSlice(&doc.ReaderIDs, func(s *uuid.UUID) User { return userMap[*s] }))

	return nil
}

func getUniqueDocMemberIDs(watcherIDs, readerIDs, editorIDs []uuid.UUID) []uuid.UUID {
	editorSet := make(map[uuid.UUID]bool, len(editorIDs))
	for _, id := range editorIDs {
		editorSet[id] = true
	}

	filteredWatchers := make([]uuid.UUID, 0, len(watcherIDs))
	for _, id := range watcherIDs {
		if !editorSet[id] {
			filteredWatchers = append(filteredWatchers, id)
		}
	}

	return utils.MergeUniqueSlices(filteredWatchers, readerIDs)
}

// UniqueDocSlug строит адрес документа: слаг родителя, «/», транслит
// названия. Адрес уникален в пространстве, при совпадении добавляется
// числовой суффикс.
func UniqueDocSlug(db *gorm.DB, workspaceId uuid.UUID, parentSlug, title string, selfId uuid.UUID) (string, error) {
	base := utils.Slugify(title)
	if parentSlug != "" {
		base = parentSlug + "/" + base
	}

	var taken []string
	if err := db.Model(&Doc{}).
		Where("workspace_id = ?", workspaceId).
		Where("id <> ?", selfId).
		Where("slug LIKE ?", base+"%").
		Pluck("slug", &taken).Error; err != nil {
		return "", err
	}
	if !slices.Contains(taken, base) {
		return base, nil
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s-%d", base, i)
		if !slices.Contains(taken, candidate) {
			return candidate, nil
		}
	}
}

// DocSlugForTitle — адрес документа под название. Слаг родителя берётся из
// загруженного ParentDoc, иначе читается по ParentDocID. Адрес всегда
// строится здесь, снаружи не задаётся.
func DocSlugForTitle(db *gorm.DB, doc *Doc, title string) (string, error) {
	parentSlug := ""
	switch {
	case doc.ParentDoc != nil:
		parentSlug = doc.ParentDoc.Slug
	case doc.ParentDocID.Valid:
		if err := db.Model(&Doc{}).Where("id = ?", doc.ParentDocID.UUID).Pluck("slug", &parentSlug).Error; err != nil {
			return "", err
		}
	}
	return UniqueDocSlug(db, doc.WorkspaceId, parentSlug, title, doc.ID)
}

// RenameDocSubtree переписывает адреса потомков после смены адреса документа.
func RenameDocSubtree(db *gorm.DB, workspaceId uuid.UUID, oldSlug, newSlug string) error {
	if oldSlug == "" || oldSlug == newSlug {
		return nil
	}
	return db.Model(&Doc{}).
		Where("workspace_id = ?", workspaceId).
		Where("slug LIKE ?", oldSlug+"/%").
		UpdateColumn("slug", gorm.Expr("? || substr(slug, ?)", newSlug, len(oldSlug)+1)).Error
}
