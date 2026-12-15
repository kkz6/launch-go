package migrations

import (
	"time"

	"gorm.io/gorm"
)

func init() {
	Register(Migration{
		ID:        "0081_12_15_000000_add_software_selection_saved",
		Name:      "Record explicit server software selections",
		Timestamp: time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC),
		Up:        addSoftwareSelectionSaved,
	})
}

func addSoftwareSelectionSaved(db *gorm.DB) error {
	if db.Migrator().HasColumn("servers", "software_selection_saved") {
		return nil
	}
	return db.Exec("ALTER TABLE servers ADD COLUMN software_selection_saved BOOLEAN NOT NULL DEFAULT FALSE").Error
}
