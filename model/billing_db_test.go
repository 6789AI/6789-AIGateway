package model

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// The standard SQLite fixture uses one connection. The same cases can be run
// against isolated tables on a configured SQL server.
func setupBillingTestDB(t *testing.T, extraTables ...any) {
	t.Helper()
	dialect := common.DatabaseType(os.Getenv("TEST_BILLING_DIALECT"))
	var driver gorm.Dialector
	switch dialect {
	case "", common.DatabaseTypeSQLite:
		truncateTables(t)
		return
	case common.DatabaseTypeMySQL:
		require.NotEmpty(t, os.Getenv("TEST_MYSQL_DSN"))
		driver = mysql.Open(os.Getenv("TEST_MYSQL_DSN"))
	case common.DatabaseTypePostgreSQL:
		require.NotEmpty(t, os.Getenv("TEST_POSTGRES_DSN"))
		driver = postgres.Open(os.Getenv("TEST_POSTGRES_DSN"))
	default:
		t.Fatalf("unsupported billing test dialect %q", dialect)
	}
	prefix := fmt.Sprintf("bill_%x_", time.Now().UnixNano())
	db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: prefix}})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	tables := append([]any{&User{}, &Log{}}, extraTables...)
	previous, previousLog := DB, LOG_DB
	prevMain, prevLog := common.MainDatabaseType(), common.LogDatabaseType()
	DB, LOG_DB = db, db
	common.SetDatabaseTypes(dialect, dialect)
	initCol()
	t.Cleanup(func() {
		DB, LOG_DB = previous, previousLog
		common.SetDatabaseTypes(prevMain, prevLog)
		initCol()
		assert.NoError(t, db.Migrator().DropTable(tables...))
		assert.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(tables...))
}
