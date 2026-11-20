package db

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ConnectGORM opens a GORM handle backed by direct Supabase PostgreSQL (non Data API).
// It strips Prisma-style ?pgbouncer=true query flags and enables PreferSimpleProtocol
// when requested or when pgbouncer=true (for Supabase transaction pooler port 6543).
func ConnectGORM(ctx context.Context, databaseURL string, simpleProtocol bool) (*gorm.DB, error) {
	if databaseURL == "" {
		return nil, errors.New("DATABASE_URL is empty")
	}
	cleanURL, hasPgBouncer := sanitizeConnURL(databaseURL)
	if hasPgBouncer {
		simpleProtocol = true
	}

	gdb, err := gorm.Open(postgres.New(postgres.Config{
		DSN:                  cleanURL,
		PreferSimpleProtocol: simpleProtocol,
	}), &gorm.Config{
		Logger:                 logger.Default.LogMode(logger.Silent),
		SkipDefaultTransaction: true,
		PrepareStmt:            false,
	})
	if err != nil {
		return nil, err
	}

	sqlDB, err := gdb.DB()
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(10)
	sqlDB.SetMaxIdleConns(1)
	sqlDB.SetConnMaxLifetime(5 * time.Minute)
	sqlDB.SetConnMaxIdleTime(2 * time.Minute)

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(pingCtx); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	return gdb, nil
}

// Ping checks whether the underlying SQL connection is reachable.
func Ping(ctx context.Context, gdb *gorm.DB) error {
	sqlDB, err := gdb.DB()
	if err != nil {
		return err
	}
	return sqlDB.PingContext(ctx)
}

// Close closes the underlying database connection pool.
func Close(gdb *gorm.DB) error {
	sqlDB, err := gdb.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

func sanitizeConnURL(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return raw, false
	}
	q := u.Query()
	hasPgBouncer := strings.EqualFold(q.Get("pgbouncer"), "true")
	if q.Has("pgbouncer") {
		q.Del("pgbouncer")
		u.RawQuery = q.Encode()
	}
	return u.String(), hasPgBouncer
}
