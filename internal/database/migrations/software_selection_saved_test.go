package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestSoftwareSelectionMigrationPreservesExistingProfiles(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	require.NoError(t, db.Exec("CREATE TABLE servers (id INTEGER PRIMARY KEY)").Error)
	require.NoError(t, db.Exec("INSERT INTO servers (id) VALUES (1)").Error)
	require.NoError(t, addSoftwareSelectionSaved(db))

	require.NoError(t, db.Exec("INSERT INTO servers (id) VALUES (2)").Error)
	require.NoError(t, db.Exec("INSERT INTO servers (id, software_selection_saved) VALUES (3, TRUE)").Error)
	require.NoError(t, addSoftwareSelectionSaved(db))

	var selections []bool
	require.NoError(t, db.Table("servers").Order("id").Pluck("software_selection_saved", &selections).Error)
	require.Equal(t, []bool{false, false, true}, selections)
}
