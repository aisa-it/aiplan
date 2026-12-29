package business

import (
	"log/slog"

	tracker "github.com/aisa-it/aiplan/aiplan.go/pkg/activity-tracker"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dao"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dto"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/types"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/types/activities"
	"gorm.io/gorm"
)

// SetDocProperty устанавливает значение кастомного поля документа и пишет
// фактическое изменение в активность документа. Единая точка для HTTP и MCP;
// право на действие проверяет вызывающий. Ошибки проверки - apierrors
func (b *Business) SetDocProperty(doc *dao.Doc, templateId string, value any, actor *dao.User) (*dto.DocProperty, error) {
	template, err := dao.GetDocPropertyTemplate(b.db, doc.WorkspaceId, templateId)
	if err != nil {
		return nil, err
	}
	stored, err := dao.PrepareDocPropertyValue(template.Type, value)
	if err != nil {
		return nil, err
	}

	var old string
	if err := b.db.Transaction(func(tx *gorm.DB) error {
		old, err = dao.SetDocPropertyValue(tx, doc, template, stored, actor.ID)
		return err
	}); err != nil {
		return nil, err
	}

	if old != stored {
		// Значение уже сохранено: сбой записи истории не отменяет изменение
		if err := b.st.TrackVerb(types.LayerDoc, activities.VerbUpdated, doc, actor,
			tracker.WithField(activities.DocProperty.Field),
			tracker.WithOldVal(dao.DocPropertyDisplayValue(template.Type, old)),
			tracker.WithNewVal(dao.DocPropertyDisplayValue(template.Type, stored)),
			tracker.WithOldID(template.Id),
			tracker.WithNewID(template.Id),
		); err != nil {
			slog.Error("track doc property change", "doc", doc.ID, "template", template.Id, "error", err)
		}
	}

	prop := template.PropertyDTO(doc.ID, stored)
	return &prop, nil
}
