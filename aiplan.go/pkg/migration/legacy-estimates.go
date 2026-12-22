package migration

import (
	"log/slog"

	"gorm.io/gorm"
)

// DropLegacyEstimates удаляет шкалы баллов оценок: таблицы и колонки, которые
// кодом больше не используются. AutoMigrate сам ничего не удаляет. Повторный
// запуск ничего не трогает.
func DropLegacyEstimates(db *gorm.DB) error {
	m := db.Migrator()

	// estimate_points ссылается на estimates, поэтому удаляется первой.
	for _, table := range []string{"estimate_points", "estimates"} {
		if !m.HasTable(table) {
			continue
		}
		var rows int64
		if err := db.Table(table).Count(&rows).Error; err != nil {
			return err
		}
		if err := db.Exec("DROP TABLE " + table + " CASCADE").Error; err != nil {
			return err
		}
		slog.Info("Legacy table dropped", "table", table, "rows", rows)
	}

	// CASCADE: от projects.estimate_id зависит генерируемая колонка hash,
	// её заново создаёт triggers.sql.
	for _, c := range []struct{ table, column string }{
		{"issues", "estimate_point"},
		{"projects", "estimate_id"},
	} {
		if !m.HasTable(c.table) || !m.HasColumn(c.table, c.column) {
			continue
		}
		if err := db.Exec("ALTER TABLE " + c.table + " DROP COLUMN " + c.column + " CASCADE").Error; err != nil {
			return err
		}
		slog.Info("Legacy column dropped", "table", c.table, "column", c.column)
	}
	return nil
}
