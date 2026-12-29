// Кастомные поля документов: шаблоны общие на пространство, значения хранятся
// у документа. Каждый документ пространства показывает все шаблоны; поле без
// записи значения отдаётся значением по умолчанию своего типа.
package dao

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/apierrors"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dto"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/types"
	"github.com/gofrs/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	DocPropertyNameMaxLen   = 100
	DocPropertyStringMaxLen = 1000
)

var docPropertyTypes = []string{"string", "number", "boolean"}

// IsDocPropertyType: допустимый тип поля документа
func IsDocPropertyType(propType string) bool {
	return slices.Contains(docPropertyTypes, propType)
}

// WorkspaceDocPropertyTemplate - шаблон поля документов пространства
type WorkspaceDocPropertyTemplate struct {
	Id          uuid.UUID `gorm:"primaryKey;type:uuid"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
	CreatedById uuid.NullUUID `gorm:"type:uuid" extensions:"x-nullable"`
	UpdatedById uuid.NullUUID `gorm:"type:uuid" extensions:"x-nullable"`

	WorkspaceId uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:wdpt_ws_name_idx,priority:1"`
	// Name уникально в пространстве без учёта регистра
	Name string `gorm:"not null;uniqueIndex:wdpt_ws_name_idx,priority:2,expression:lower(name)"`
	// Type - string, number или boolean; после создания не меняется:
	// сохранённые значения перестали бы соответствовать типу
	Type      string `gorm:"not null"`
	SortOrder int    `gorm:"default:0"`
}

func (WorkspaceDocPropertyTemplate) TableName() string { return "workspace_doc_property_templates" }

func (t *WorkspaceDocPropertyTemplate) ToDTO() *dto.DocPropertyTemplate {
	if t == nil {
		return nil
	}
	return &dto.DocPropertyTemplate{
		Id:          t.Id,
		WorkspaceId: t.WorkspaceId,
		Name:        t.Name,
		Type:        t.Type,
		SortOrder:   t.SortOrder,
		CreatedAt:   t.CreatedAt,
		UpdatedAt:   t.UpdatedAt,
	}
}

// PropertyDTO - поле документа по шаблону и хранимому значению
func (t *WorkspaceDocPropertyTemplate) PropertyDTO(docId uuid.UUID, stored string) dto.DocProperty {
	return dto.DocProperty{
		TemplateId: t.Id,
		DocId:      docId,
		Name:       t.Name,
		Type:       t.Type,
		SortOrder:  t.SortOrder,
		Value:      ParsePropertyValue(t.Type, stored),
	}
}

// DocProperty - значение поля в документе. Пустого значения в таблице нет:
// сброс удаляет запись
type DocProperty struct {
	Id          uuid.UUID `gorm:"primaryKey;type:uuid"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
	CreatedById uuid.NullUUID `gorm:"type:uuid" extensions:"x-nullable"`
	UpdatedById uuid.NullUUID `gorm:"type:uuid" extensions:"x-nullable"`

	WorkspaceId uuid.UUID `gorm:"type:uuid;not null;index"`
	DocId       uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:doc_property_unique_idx,priority:1"`
	TemplateId  uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:doc_property_unique_idx,priority:2;index"`

	Value string `gorm:"type:text"`
}

func (DocProperty) TableName() string { return "doc_properties" }

// PrepareDocPropertyTemplateName проверяет название шаблона: непустое после
// обрезки пробелов, не длиннее DocPropertyNameMaxLen и свободное в пространстве
// без учёта регистра (excludeId - сам изменяемый шаблон). Возвращает обрезанное название
func PrepareDocPropertyTemplateName(db *gorm.DB, workspaceId, excludeId uuid.UUID, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", apierrors.ErrPropertyTemplateNameRequired
	}
	if utf8.RuneCountInString(name) > DocPropertyNameMaxLen {
		return "", apierrors.ErrDocPropertyNameTooLong
	}
	// Сравнение в Go, а не lower() в SQL: при локали C Postgres не меняет
	// регистр кириллицы. Индекс по lower(name) остаётся страховкой от гонки
	var names []string
	if err := db.Model(&WorkspaceDocPropertyTemplate{}).
		Where("workspace_id = ? AND id <> ?", workspaceId, excludeId).
		Pluck("name", &names).Error; err != nil {
		return "", err
	}
	if slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) }) {
		return "", apierrors.ErrDocPropertyNameExists
	}
	return name, nil
}

// PrepareDocPropertyValue проверяет значение по типу поля и возвращает строку
// для хранения. Пустая строка - сброс к значению по умолчанию: null для любого
// типа, "" для string и number, false для boolean
func PrepareDocPropertyValue(propType string, value any) (string, error) {
	if !IsDocPropertyType(propType) {
		return "", apierrors.ErrDocPropertyTypeInvalid
	}
	if value == nil {
		return "", nil
	}
	if err := types.ValidatePropertyValue(propType, nil, value); err != nil {
		return "", apierrors.ErrPropertyValueValidationFailed
	}
	switch propType {
	case "number":
		// Валидность уже проверена, здесь только каноническая запись
		s, _ := types.NormalizeNumberValue(value)
		return s, nil
	case "boolean":
		if value.(bool) {
			return "true", nil
		}
		return "", nil
	default:
		s := value.(string)
		if utf8.RuneCountInString(s) > DocPropertyStringMaxLen {
			return "", apierrors.ErrPropertyValueValidationFailed
		}
		return s, nil
	}
}

// DocPropertyDisplayValue - хранимое значение в виде для истории изменений:
// у boolean пустое значение означает false
func DocPropertyDisplayValue(propType, stored string) string {
	if propType == "boolean" && stored == "" {
		return "false"
	}
	return stored
}

// GetDocPropertyTemplate - шаблон поля пространства. Шаблон другого пространства
// и некорректный id - ErrPropertyTemplateNotFound
func GetDocPropertyTemplate(db *gorm.DB, workspaceId uuid.UUID, templateId string) (*WorkspaceDocPropertyTemplate, error) {
	id, err := uuid.FromString(templateId)
	if err != nil {
		return nil, apierrors.ErrPropertyTemplateNotFound
	}
	var template WorkspaceDocPropertyTemplate
	if err := db.Where("id = ? AND workspace_id = ?", id, workspaceId).First(&template).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apierrors.ErrPropertyTemplateNotFound
		}
		return nil, err
	}
	return &template, nil
}

// ListDocProperties - все поля пространства документа с текущими значениями,
// в порядке шаблонов
func ListDocProperties(db *gorm.DB, doc *Doc) ([]dto.DocProperty, error) {
	var templates []WorkspaceDocPropertyTemplate
	if err := db.Where("workspace_id = ?", doc.WorkspaceId).
		Order("sort_order, created_at").
		Find(&templates).Error; err != nil {
		return nil, err
	}

	var props []DocProperty
	if err := db.Where("doc_id = ?", doc.ID).Find(&props).Error; err != nil {
		return nil, err
	}
	values := make(map[uuid.UUID]string, len(props))
	for _, p := range props {
		values[p.TemplateId] = p.Value
	}

	result := make([]dto.DocProperty, 0, len(templates))
	for i := range templates {
		result = append(result, templates[i].PropertyDTO(doc.ID, values[templates[i].Id]))
	}
	return result, nil
}

// SetDocPropertyValue сохраняет подготовленное значение поля документа (пустое
// удаляет запись) и возвращает прежнее хранимое значение. Вызывать в транзакции:
// строка значения блокируется до конца транзакции
func SetDocPropertyValue(tx *gorm.DB, doc *Doc, template *WorkspaceDocPropertyTemplate, value string, actorId uuid.UUID) (string, error) {
	var prop DocProperty
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("doc_id = ? AND template_id = ?", doc.ID, template.Id).
		First(&prop).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	old := prop.Value
	actor := uuid.NullUUID{UUID: actorId, Valid: true}

	switch {
	case old == value:
		return old, nil
	case value == "":
		return old, tx.Where("id = ?", prop.Id).Delete(&DocProperty{}).Error
	default:
		// Upsert: одновременная первая запись того же поля не упадёт на уникальном индексе
		return old, tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "doc_id"}, {Name: "template_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at", "updated_by_id"}),
		}).Create(&DocProperty{
			Id:          GenUUID(),
			CreatedById: actor,
			UpdatedById: actor,
			WorkspaceId: doc.WorkspaceId,
			DocId:       doc.ID,
			TemplateId:  template.Id,
			Value:       value,
		}).Error
	}
}

// DeleteDocPropertyTemplate удаляет шаблон и его значения во всех документах.
// История изменений поля в активности остаётся
func DeleteDocPropertyTemplate(tx *gorm.DB, template *WorkspaceDocPropertyTemplate) error {
	if err := tx.Where("template_id = ?", template.Id).Delete(&DocProperty{}).Error; err != nil {
		return err
	}
	return tx.Where("id = ?", template.Id).Delete(&WorkspaceDocPropertyTemplate{}).Error
}
