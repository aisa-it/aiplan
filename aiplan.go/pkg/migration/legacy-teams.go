package migration

import (
	"log/slog"

	"gorm.io/gorm"
)

// DropLegacyTeams удаляет таблицы команд прежнего формата: они остались от старой
// схемы и кодом не использовались. Новые таблицы создаёт AutoMigrate следом.
// Прежний формат узнаётся по отсутствию новых колонок, поэтому повторный запуск
// ничего не трогает.
func DropLegacyTeams(db *gorm.DB) error {
	m := db.Migrator()
	for _, t := range []struct{ table, newColumn string }{
		// team_members ссылается на teams, поэтому удаляется первой.
		{"team_members", "role_id"},
		{"teams", "lead_id"},
	} {
		if !m.HasTable(t.table) || m.HasColumn(t.table, t.newColumn) {
			continue
		}
		var rows int64
		if err := db.Table(t.table).Count(&rows).Error; err != nil {
			return err
		}
		if err := db.Exec("DROP TABLE " + t.table + " CASCADE").Error; err != nil {
			return err
		}
		slog.Info("Legacy table dropped", "table", t.table, "rows", rows)
	}
	return nil
}
