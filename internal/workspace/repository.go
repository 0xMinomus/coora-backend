package workspace

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	Create(ctx context.Context, userID, name, description string) (Workspace, error)
	ListForUser(ctx context.Context, userID string) ([]Workspace, error)
	GetForUser(ctx context.Context, workspaceID, userID string) (Workspace, error)
	Update(ctx context.Context, workspaceID, name, description string) (Workspace, error)
	Delete(ctx context.Context, workspaceID string) error

	GetMemberRole(ctx context.Context, workspaceID, userID string) (string, error)
	IsMember(ctx context.Context, workspaceID, userID string) (bool, error)
	ListMembers(ctx context.Context, workspaceID string) ([]Member, error)
	UpdateMemberRole(ctx context.Context, workspaceID, targetUserID, role string) error
	RemoveMember(ctx context.Context, workspaceID, targetUserID string) error

	CreateInvitation(ctx context.Context, workspaceID, createdBy, email, role string, ttl time.Duration) (CreatedInvitation, error)
	ListInvitations(ctx context.Context, workspaceID string) ([]Invitation, error)
	RevokeInvitation(ctx context.Context, workspaceID, invitationID string) error
	AcceptInvitation(ctx context.Context, plainToken, userID, userEmail string) (Workspace, error)
}

type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

func (r *PostgresRepository) Create(ctx context.Context, userID, name, description string) (Workspace, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Workspace{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var ws Workspace
	err = tx.QueryRow(ctx, `
		INSERT INTO workspaces (name, description, created_by)
		VALUES ($1, $2, $3)
		RETURNING id, name, description, created_by, created_at, updated_at
	`, strings.TrimSpace(name), strings.TrimSpace(description), userID).Scan(
		&ws.ID, &ws.Name, &ws.Description, &ws.CreatedBy, &ws.CreatedAt, &ws.UpdatedAt,
	)
	if err != nil {
		return Workspace{}, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO workspace_members (workspace_id, user_id, role)
		VALUES ($1, $2, 'owner')
	`, ws.ID, userID); err != nil {
		return Workspace{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Workspace{}, err
	}
	ws.Role = "owner"
	return ws, nil
}

func (r *PostgresRepository) ListForUser(ctx context.Context, userID string) ([]Workspace, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT w.id, w.name, w.description, w.created_by, wm.role, w.created_at, w.updated_at
		FROM workspaces w
		JOIN workspace_members wm ON wm.workspace_id = w.id
		WHERE wm.user_id = $1
		ORDER BY w.updated_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Workspace{}
	for rows.Next() {
		var ws Workspace
		if err := rows.Scan(&ws.ID, &ws.Name, &ws.Description, &ws.CreatedBy, &ws.Role, &ws.CreatedAt, &ws.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, ws)
	}
	return out, rows.Err()
}

func (r *PostgresRepository) GetForUser(ctx context.Context, workspaceID, userID string) (Workspace, error) {
	var ws Workspace
	err := r.pool.QueryRow(ctx, `
		SELECT w.id, w.name, w.description, w.created_by, wm.role, w.created_at, w.updated_at
		FROM workspaces w
		JOIN workspace_members wm ON wm.workspace_id = w.id
		WHERE w.id = $1 AND wm.user_id = $2
	`, workspaceID, userID).Scan(
		&ws.ID, &ws.Name, &ws.Description, &ws.CreatedBy, &ws.Role, &ws.CreatedAt, &ws.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Workspace{}, ErrWorkspaceNotFound
	}
	return ws, err
}

func (r *PostgresRepository) Update(ctx context.Context, workspaceID, name, description string) (Workspace, error) {
	var ws Workspace
	err := r.pool.QueryRow(ctx, `
		UPDATE workspaces
		SET name = COALESCE(NULLIF($2, ''), name),
		    description = COALESCE($3, description),
		    updated_at = NOW()
		WHERE id = $1
		RETURNING id, name, description, created_by, created_at, updated_at
	`, workspaceID, strings.TrimSpace(name), strings.TrimSpace(description)).Scan(
		&ws.ID, &ws.Name, &ws.Description, &ws.CreatedBy, &ws.CreatedAt, &ws.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Workspace{}, ErrWorkspaceNotFound
	}
	return ws, err
}

func (r *PostgresRepository) Delete(ctx context.Context, workspaceID string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM workspaces WHERE id = $1`, workspaceID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrWorkspaceNotFound
	}
	return nil
}

func (r *PostgresRepository) GetMemberRole(ctx context.Context, workspaceID, userID string) (string, error) {
	var role string
	err := r.pool.QueryRow(ctx, `
		SELECT role FROM workspace_members
		WHERE workspace_id = $1 AND user_id = $2
	`, workspaceID, userID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrForbidden
	}
	return role, err
}

func (r *PostgresRepository) IsMember(ctx context.Context, workspaceID, userID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM workspace_members
			WHERE workspace_id = $1 AND user_id = $2
		)
	`, workspaceID, userID).Scan(&exists)
	return exists, err
}

func (r *PostgresRepository) ListMembers(ctx context.Context, workspaceID string) ([]Member, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT wm.workspace_id, wm.user_id, u.email, u.display_name, u.avatar_url, wm.role, wm.joined_at
		FROM workspace_members wm
		JOIN users u ON u.id = wm.user_id
		WHERE wm.workspace_id = $1
		ORDER BY wm.joined_at ASC
	`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Member{}
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.WorkspaceID, &m.UserID, &m.Email, &m.DisplayName, &m.AvatarURL, &m.Role, &m.JoinedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *PostgresRepository) UpdateMemberRole(ctx context.Context, workspaceID, targetUserID, role string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE workspace_members
		SET role = $3
		WHERE workspace_id = $1 AND user_id = $2
	`, workspaceID, targetUserID, role)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrMemberNotFound
	}
	return nil
}

func (r *PostgresRepository) RemoveMember(ctx context.Context, workspaceID, targetUserID string) error {
	var ownerCount int
	var targetRole string
	err := r.pool.QueryRow(ctx, `SELECT role FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, workspaceID, targetUserID).Scan(&targetRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMemberNotFound
	}
	if err != nil {
		return err
	}
	if targetRole == "owner" {
		if err := r.pool.QueryRow(ctx, `SELECT COUNT(*) FROM workspace_members WHERE workspace_id = $1 AND role = 'owner'`, workspaceID).Scan(&ownerCount); err != nil {
			return err
		}
		if ownerCount <= 1 {
			return ErrCannotRemoveOwner
		}
	}
	_, err = r.pool.Exec(ctx, `DELETE FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, workspaceID, targetUserID)
	return err
}

func (r *PostgresRepository) CreateInvitation(ctx context.Context, workspaceID, createdBy, email, role string, ttl time.Duration) (CreatedInvitation, error) {
	if role != "owner" {
		role = "member"
	}
	if ttl <= 0 {
		ttl = 72 * time.Hour
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return CreatedInvitation{}, err
	}
	plain := base64.RawURLEncoding.EncodeToString(buf)
	hash := hashInviteToken(plain)
	exp := time.Now().UTC().Add(ttl)

	var inv Invitation
	err := r.pool.QueryRow(ctx, `
		INSERT INTO invitations (workspace_id, created_by, email, token_hash, role, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, workspace_id, created_by, email, role, expires_at, accepted_at, revoked_at, created_at
	`, workspaceID, createdBy, strings.ToLower(strings.TrimSpace(email)), hash, role, exp).Scan(
		&inv.ID, &inv.WorkspaceID, &inv.CreatedBy, &inv.Email, &inv.Role, &inv.ExpiresAt, &inv.AcceptedAt, &inv.RevokedAt, &inv.CreatedAt,
	)
	if err != nil {
		return CreatedInvitation{}, err
	}
	return CreatedInvitation{Invitation: inv, Token: plain}, nil
}

func (r *PostgresRepository) ListInvitations(ctx context.Context, workspaceID string) ([]Invitation, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, workspace_id, created_by, email, role, expires_at, accepted_at, revoked_at, created_at
		FROM invitations
		WHERE workspace_id = $1
		ORDER BY created_at DESC
	`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Invitation{}
	for rows.Next() {
		var inv Invitation
		if err := rows.Scan(&inv.ID, &inv.WorkspaceID, &inv.CreatedBy, &inv.Email, &inv.Role, &inv.ExpiresAt, &inv.AcceptedAt, &inv.RevokedAt, &inv.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

func (r *PostgresRepository) RevokeInvitation(ctx context.Context, workspaceID, invitationID string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE invitations
		SET revoked_at = NOW()
		WHERE id = $1 AND workspace_id = $2 AND revoked_at IS NULL AND accepted_at IS NULL
	`, invitationID, workspaceID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrInvitationInvalid
	}
	return nil
}

func (r *PostgresRepository) AcceptInvitation(ctx context.Context, plainToken, userID, userEmail string) (Workspace, error) {
	hash := hashInviteToken(plainToken)
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Workspace{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var invID, workspaceID, invEmail, role string
	var expiresAt time.Time
	var acceptedAt, revokedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT id, workspace_id, email, role, expires_at, accepted_at, revoked_at
		FROM invitations
		WHERE token_hash = $1
		FOR UPDATE
	`, hash).Scan(&invID, &workspaceID, &invEmail, &role, &expiresAt, &acceptedAt, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Workspace{}, ErrInvitationInvalid
	}
	if err != nil {
		return Workspace{}, err
	}
	if revokedAt != nil || acceptedAt != nil || time.Now().UTC().After(expiresAt) {
		return Workspace{}, ErrInvitationInvalid
	}
	if invEmail != "" && !strings.EqualFold(invEmail, strings.TrimSpace(userEmail)) {
		return Workspace{}, ErrForbidden
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO workspace_members (workspace_id, user_id, role)
		VALUES ($1, $2, $3)
		ON CONFLICT (workspace_id, user_id) DO NOTHING
	`, workspaceID, userID, role); err != nil {
		return Workspace{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE invitations
		SET accepted_at = NOW(), accepted_by = $2
		WHERE id = $1
	`, invID, userID); err != nil {
		return Workspace{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Workspace{}, err
	}
	return r.GetForUser(ctx, workspaceID, userID)
}

func hashInviteToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}
