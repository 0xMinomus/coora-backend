package chat

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	List(ctx context.Context, workspaceID, channel string, limit int, before *time.Time) ([]Message, error)
	Create(ctx context.Context, workspaceID, channel, senderID, content string, replyToID *string) (Message, error)
	Update(ctx context.Context, workspaceID, messageID, senderID, content string) (Message, error)
	Delete(ctx context.Context, workspaceID, messageID, senderID string) error
}

type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

func (r *PostgresRepository) List(ctx context.Context, workspaceID, channel string, limit int, before *time.Time) ([]Message, error) {
	if channel == "" {
		channel = "general"
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	query := `
		SELECT m.id, m.workspace_id, m.channel, m.sender_id, u.display_name, m.content, m.reply_to_id, m.created_at, m.edited_at
		FROM messages m
		JOIN users u ON u.id = m.sender_id
		WHERE m.workspace_id = $1 AND m.channel = $2
	`
	args := []any{workspaceID, channel}
	if before != nil {
		query += ` AND m.created_at < $3 ORDER BY m.created_at DESC LIMIT $4`
		args = append(args, *before, limit)
	} else {
		query += ` ORDER BY m.created_at DESC LIMIT $3`
		args = append(args, limit)
	}

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Message{}
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.WorkspaceID, &m.Channel, &m.SenderID, &m.SenderName, &m.Content, &m.ReplyToID, &m.CreatedAt, &m.EditedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *PostgresRepository) Create(ctx context.Context, workspaceID, channel, senderID, content string, replyToID *string) (Message, error) {
	if channel == "" {
		channel = "general"
	}
	var m Message
	err := r.pool.QueryRow(ctx, `
		WITH inserted AS (
			INSERT INTO messages (workspace_id, channel, sender_id, content, reply_to_id)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id, workspace_id, channel, sender_id, content, reply_to_id, created_at, edited_at
		)
		SELECT i.id, i.workspace_id, i.channel, i.sender_id, u.display_name, i.content, i.reply_to_id, i.created_at, i.edited_at
		FROM inserted i
		JOIN users u ON u.id = i.sender_id
	`, workspaceID, channel, senderID, strings.TrimSpace(content), replyToID).Scan(
		&m.ID, &m.WorkspaceID, &m.Channel, &m.SenderID, &m.SenderName, &m.Content, &m.ReplyToID, &m.CreatedAt, &m.EditedAt,
	)
	return m, err
}

func (r *PostgresRepository) Update(ctx context.Context, workspaceID, messageID, senderID, content string) (Message, error) {
	var owner string
	err := r.pool.QueryRow(ctx, `SELECT sender_id FROM messages WHERE workspace_id = $1 AND id = $2`, workspaceID, messageID).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return Message{}, ErrMessageNotFound
	}
	if err != nil {
		return Message{}, err
	}
	if owner != senderID {
		return Message{}, ErrForbidden
	}

	var m Message
	err = r.pool.QueryRow(ctx, `
		WITH updated AS (
			UPDATE messages
			SET content = $3, edited_at = NOW()
			WHERE workspace_id = $1 AND id = $2
			RETURNING id, workspace_id, channel, sender_id, content, reply_to_id, created_at, edited_at
		)
		SELECT u2.id, u2.workspace_id, u2.channel, u2.sender_id, usr.display_name, u2.content, u2.reply_to_id, u2.created_at, u2.edited_at
		FROM updated u2
		JOIN users usr ON usr.id = u2.sender_id
	`, workspaceID, messageID, strings.TrimSpace(content)).Scan(
		&m.ID, &m.WorkspaceID, &m.Channel, &m.SenderID, &m.SenderName, &m.Content, &m.ReplyToID, &m.CreatedAt, &m.EditedAt,
	)
	return m, err
}

func (r *PostgresRepository) Delete(ctx context.Context, workspaceID, messageID, senderID string) error {
	var owner string
	err := r.pool.QueryRow(ctx, `SELECT sender_id FROM messages WHERE workspace_id = $1 AND id = $2`, workspaceID, messageID).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMessageNotFound
	}
	if err != nil {
		return err
	}
	if owner != senderID {
		return ErrForbidden
	}
	_, err = r.pool.Exec(ctx, `DELETE FROM messages WHERE workspace_id = $1 AND id = $2`, workspaceID, messageID)
	return err
}
