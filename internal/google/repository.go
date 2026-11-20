package google

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	UpsertOAuthConnection(ctx context.Context, conn OAuthConnection) error
	GetOAuthConnection(ctx context.Context, userID string) (OAuthConnection, error)
	DeleteOAuthConnection(ctx context.Context, userID string) error

	UpsertFileLink(ctx context.Context, link FileLink) (FileLink, error)
	ListFileLinks(ctx context.Context, workspaceID string) ([]FileLink, error)
	DeleteFileLink(ctx context.Context, workspaceID, linkID string) error
}

type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

func (r *PostgresRepository) UpsertOAuthConnection(ctx context.Context, conn OAuthConnection) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO oauth_connections (user_id, provider, google_email, granted_scope, refresh_token_enc, access_token_enc, token_expiry)
		VALUES ($1, 'google', $2, $3, $4, $5, $6)
		ON CONFLICT (user_id) DO UPDATE SET
			google_email = EXCLUDED.google_email,
			granted_scope = EXCLUDED.granted_scope,
			refresh_token_enc = CASE WHEN EXCLUDED.refresh_token_enc <> '' THEN EXCLUDED.refresh_token_enc ELSE oauth_connections.refresh_token_enc END,
			access_token_enc = EXCLUDED.access_token_enc,
			token_expiry = EXCLUDED.token_expiry,
			updated_at = NOW()
	`, conn.UserID, conn.GoogleEmail, conn.GrantedScope, conn.RefreshTokenEnc, conn.AccessTokenEnc, conn.TokenExpiry)
	return err
}

func (r *PostgresRepository) GetOAuthConnection(ctx context.Context, userID string) (OAuthConnection, error) {
	var c OAuthConnection
	err := r.pool.QueryRow(ctx, `
		SELECT id, user_id, provider, google_email, granted_scope, refresh_token_enc, access_token_enc, token_expiry, created_at, updated_at
		FROM oauth_connections
		WHERE user_id = $1
	`, userID).Scan(
		&c.ID, &c.UserID, &c.Provider, &c.GoogleEmail, &c.GrantedScope,
		&c.RefreshTokenEnc, &c.AccessTokenEnc, &c.TokenExpiry, &c.CreatedAt, &c.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return OAuthConnection{}, ErrNotConnected
	}
	return c, err
}

func (r *PostgresRepository) DeleteOAuthConnection(ctx context.Context, userID string) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM oauth_connections WHERE user_id = $1`, userID)
	return err
}

func (r *PostgresRepository) UpsertFileLink(ctx context.Context, link FileLink) (FileLink, error) {
	var out FileLink
	err := r.pool.QueryRow(ctx, `
		INSERT INTO google_file_links (workspace_id, owner_user_id, google_file_id, file_type, title, mime_type, web_view_url, embed_url, shared_anyone)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (workspace_id, google_file_id) DO UPDATE SET
			title = EXCLUDED.title,
			web_view_url = EXCLUDED.web_view_url,
			embed_url = EXCLUDED.embed_url,
			shared_anyone = EXCLUDED.shared_anyone
		RETURNING id, workspace_id, owner_user_id, google_file_id, file_type, title, mime_type, web_view_url, embed_url, shared_anyone, created_at
	`, link.WorkspaceID, link.OwnerUserID, link.GoogleFileID, link.FileType, link.Title, link.MimeType, link.WebViewURL, link.EmbedURL, link.SharedAnyone).Scan(
		&out.ID, &out.WorkspaceID, &out.OwnerUserID, &out.GoogleFileID, &out.FileType,
		&out.Title, &out.MimeType, &out.WebViewURL, &out.EmbedURL, &out.SharedAnyone, &out.CreatedAt,
	)
	out.ShareError = link.ShareError
	if kind, ok := FileKinds[out.FileType]; ok {
		out.PreviewURL = kind.EditBase + out.GoogleFileID + "/preview"
	}
	return out, err
}

func (r *PostgresRepository) ListFileLinks(ctx context.Context, workspaceID string) ([]FileLink, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, workspace_id, owner_user_id, google_file_id, file_type, title, mime_type, web_view_url, embed_url, shared_anyone, created_at
		FROM google_file_links
		WHERE workspace_id = $1
		ORDER BY created_at DESC
	`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []FileLink{}
	for rows.Next() {
		var l FileLink
		if err := rows.Scan(
			&l.ID, &l.WorkspaceID, &l.OwnerUserID, &l.GoogleFileID, &l.FileType,
			&l.Title, &l.MimeType, &l.WebViewURL, &l.EmbedURL, &l.SharedAnyone, &l.CreatedAt,
		); err != nil {
			return nil, err
		}
		if kind, ok := FileKinds[l.FileType]; ok {
			l.PreviewURL = kind.EditBase + l.GoogleFileID + "/preview"
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (r *PostgresRepository) DeleteFileLink(ctx context.Context, workspaceID, linkID string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM google_file_links WHERE workspace_id = $1 AND id = $2`, workspaceID, linkID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrFileNotFound
	}
	return nil
}
