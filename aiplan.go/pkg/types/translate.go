package types

import actField "github.com/aisa-it/aiplan/aiplan.go/pkg/types/activities"

var FieldsTranslation map[actField.ActivityField]string = map[actField.ActivityField]string{
	actField.Name.Field:           "Название",
	actField.Parent.Field:         "Родитель",
	actField.Priority.Field:       "Приоритет",
	actField.Status.Field:         "Статус",
	actField.Description.Field:    "Описание",
	actField.TargetDate.Field:     "Срок исполнения",
	actField.StartDate.Field:      "Дата начала",
	actField.EndDate.Field:        "Дата завершения",
	actField.CompletedAt.Field:    "Дата завершения",
	actField.Label.Field:          "Теги",
	actField.Assignees.Field:      "Исполнители",
	actField.Blocking.Field:       "Блокирует",
	actField.Blocks.Field:         "Заблокирована",
	actField.EstimateTime.Field:   "Оценка времени",
	actField.Worklog.Field:        "Запись работ",
	actField.WorklogComment.Field: "Комментарий записи работ",
	actField.SubIssue.Field:       "Подзадачи",
	actField.Identifier.Field:     "Идентификатор",
	actField.Emoj.Field:           "Emoji",
	actField.Title.Field:          "Название",
}

var PriorityTranslation map[string]string = map[string]string{
	"urgent": "Критический",
	"high":   "Высокий",
	"medium": "Средний",
	"low":    "Низкий",
	"":       "Не выбран",
	"<nil>":  "Не выбран",
}

var StatusTranslation map[string]string = map[string]string{
	"backlog":   "Создано",
	"unstarted": "Не начато",
	"cancelled": "Отменено",
	"completed": "Завершено",
	"started":   "Начато",
}

var RoleTranslation = map[string]string{
	"5":  "Гость",
	"10": "Участник",
	"15": "Администратор",
}

var ProjectPublicTranslate = map[string]string{
	"true":  "публичный",
	"false": "приватный"}

func TranslateMap(tMap map[string]string, str *string) string {
	key := "<nil>"
	if str != nil {
		key = *str
	}
	if v, ok := tMap[key]; ok {
		return v
	}
	return ""
}
