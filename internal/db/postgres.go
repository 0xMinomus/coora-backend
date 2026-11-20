package db

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ConnectPool opens a direct PostgreSQL pool (Supabase PostgreSQL non Data API).
// It strips Prisma-style ?pgbouncer=true query flags (which pgx treats as startup
// runtime params) and enables SimpleProtocol when requested or when pgbouncer=true.
func ConnectPool(ctx context.Context, databaseURL string, simpleProtocol bool) (*pgxpool.Pool, error) {
	if databaseURL == "" {
		return nil, errors.New("DATABASE_URL is empty")
	}
	cleanURL, hasPgBouncer := sanitizeConnURL(databaseURL)
	if hasPgBouncer {
		simpleProtocol = true
	}

	cfg, err := pgxpool.ParseConfig(cleanURL)
	if err != nil {
		return nil, err
	}
	if simpleProtocol {
		cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	}
	cfg.MaxConns = 15
	cfg.MinConns = 1
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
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
