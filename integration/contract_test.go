package integration_test

import (
	"database/sql"
	"os"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"
	_ "github.com/mattn/go-sqlite3"
	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/dialecttest"
	"github.com/modernpacifist/closure-table/mysql"
	"github.com/modernpacifist/closure-table/postgres"
	"github.com/modernpacifist/closure-table/sqlite"
)

func TestContract(t *testing.T) {
	for _, tc := range []struct {
		driver, env string
		dialect     ct.Dialect
	}{
		{"sqlite3", "", sqlite.Dialect{}},
		{"postgres", "PG_DSN", postgres.Dialect{}},
		{"mysql", "MYSQL_DSN", mysql.Dialect{}},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			dialecttest.Run(t, func(t *testing.T) (*sql.DB, ct.Dialect) {
				dsn := os.Getenv(tc.env)
				if tc.env == "" {
					dsn = t.TempDir() + "/test.db?_foreign_keys=on&_journal_mode=WAL&_busy_timeout=5000"
				} else if dsn == "" {
					t.Fatalf("%s must point to a disposable database", tc.env)
				}
				db, err := sql.Open(tc.driver, dsn)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { db.Close() })
				return db, tc.dialect
			})
		})
	}
}
