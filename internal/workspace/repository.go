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

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Repository interface {
	Create(ctx context.Context, userID, name, description string) (Workspace, error)
	ListForUser(ctx context.Context, userID string) ([]Workspace, error)
	GetForUser(ctx context.Context, workspaceID, userID string) (Workspace, error)
	Update(ctx context.Context, workspaceID, actorUserID string, name, description *string) (Workspace, error)
	Delete(ctx context.Context, workspaceID string) error

	GetMemberRole(ctx context.Context, workspaceID, userID string) (string, error)
	IsMember(ctx context.Context, workspaceID, userID string) (bool, error)
	ListMembers(ctx context.Context, workspaceID string) ([]Member, error)
	UpdateMemberRole(ctx context.Context, workspaceID, targetUserID, role string) error
	RemoveMember(ctx context.Context, workspaceID, targetUserID string) error

	CreateInvitation(ctx context.Context, workspaceID, createdBy, email, role string, ttl time.Duration) (CreatedInvitation, error)
	ListInvitations(ctx context.Context, workspaceID string) ([]Invitation, error)
	RevokeInvitation(ctx context.Context, workspaceID, invitationID string) error
	PreviewInvitation(ctx context.Context, plainToken string) (InvitationPreview, error)
	AcceptInvitation(ctx context.Context, plainToken, userID, userEmail string) (Workspace, error)
}

type workspaceRow struct {
	ID          string    `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	Name        string    `gorm:"column:name"`
	Description string    `gorm:"column:description"`
	CreatedBy   string    `gorm:"column:created_by"`
	CreatedAt   time.Time `gorm:"column:created_at"`
	UpdatedAt   time.Time `gorm:"column:updated_at"`
}

func (workspaceRow) TableName() string { return "workspaces" }

type memberRow struct {
	WorkspaceID string    `gorm:"column:workspace_id;primaryKey"`
	UserID      string    `gorm:"column:user_id;primaryKey"`
	Role        string    `gorm:"column:role"`
	JoinedAt    time.Time `gorm:"column:joined_at"`
}

func (memberRow) TableName() string { return "workspace_members" }

type invitationRow struct {
	ID          string     `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	WorkspaceID string     `gorm:"column:workspace_id"`
	CreatedBy   string     `gorm:"column:created_by"`
	Email       string     `gorm:"column:email"`
	TokenHash   string     `gorm:"column:token_hash"`
	Role        string     `gorm:"column:role"`
	ExpiresAt   time.Time  `gorm:"column:expires_at"`
	AcceptedAt  *time.Time `gorm:"column:accepted_at"`
	AcceptedBy  *string    `gorm:"column:accepted_by"`
	RevokedAt   *time.Time `gorm:"column:revoked_at"`
	CreatedAt   time.Time  `gorm:"column:created_at"`
}

func (invitationRow) TableName() string { return "invitations" }

type GormRepository struct {
	db *gorm.DB
}

func NewGormRepository(db *gorm.DB) *GormRepository {
	return &GormRepository{db: db}
}

func (r *GormRepository) Create(ctx context.Context, userID, name, description string) (Workspace, error) {
	row := workspaceRow{
		Name:        strings.TrimSpace(name),
		Description: strings.TrimSpace(description),
		CreatedBy:   userID,
	}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		return tx.Create(&memberRow{
			WorkspaceID: row.ID,
			UserID:      userID,
			Role:        "owner",
		}).Error
	})
	if err != nil {
		return Workspace{}, err
	}
	return Workspace{
		ID:          row.ID,
		Name:        row.Name,
		Description: row.Description,
		CreatedBy:   row.CreatedBy,
		Role:        "owner",
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}, nil
}

func (r *GormRepository) ListForUser(ctx context.Context, userID string) ([]Workspace, error) {
	out := []Workspace{}
	err := r.db.WithContext(ctx).
		Table("workspaces AS w").
		Select("w.id, w.name, w.description, w.created_by, wm.role, w.created_at, w.updated_at").
		Joins("JOIN workspace_members wm ON wm.workspace_id = w.id").
		Where("wm.user_id = ?", userID).
		Order("w.updated_at DESC").
		Limit(200).
		Scan(&out).Error
	return out, err
}

func (r *GormRepository) GetForUser(ctx context.Context, workspaceID, userID string) (Workspace, error) {
	var ws Workspace
	res := r.db.WithContext(ctx).
		Table("workspaces AS w").
		Select("w.id, w.name, w.description, w.created_by, wm.role, w.created_at, w.updated_at").
		Joins("JOIN workspace_members wm ON wm.workspace_id = w.id").
		Where("w.id = ? AND wm.user_id = ?", workspaceID, userID).
		Limit(1).
		Scan(&ws)
	if res.Error != nil {
		return Workspace{}, res.Error
	}
	if res.RowsAffected == 0 {
		return Workspace{}, ErrWorkspaceNotFound
	}
	return ws, nil
}

func (r *GormRepository) Update(ctx context.Context, workspaceID, actorUserID string, name, description *string) (Workspace, error) {
	updates := map[string]any{
		"updated_at": gorm.Expr("NOW()"),
	}
	if name != nil {
		if trimmed := strings.TrimSpace(*name); trimmed != "" {
			updates["name"] = trimmed
		}
	}
	if description != nil {
		updates["description"] = strings.TrimSpace(*description)
	}
	res := r.db.WithContext(ctx).Model(&workspaceRow{}).Where("id = ?", workspaceID).Updates(updates)
	if res.Error != nil {
		return Workspace{}, res.Error
	}
	if res.RowsAffected == 0 {
		return Workspace{}, ErrWorkspaceNotFound
	}
	return r.GetForUser(ctx, workspaceID, actorUserID)
}

func (r *GormRepository) Delete(ctx context.Context, workspaceID string) error {
	res := r.db.WithContext(ctx).Where("id = ?", workspaceID).Delete(&workspaceRow{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrWorkspaceNotFound
	}
	return nil
}

func (r *GormRepository) GetMemberRole(ctx context.Context, workspaceID, userID string) (string, error) {
	var m memberRow
	err := r.db.WithContext(ctx).
		Select("role").
		Where("workspace_id = ? AND user_id = ?", workspaceID, userID).
		First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", ErrForbidden
	}
	if err != nil {
		return "", err
	}
	return m.Role, nil
}

func (r *GormRepository) IsMember(ctx context.Context, workspaceID, userID string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&memberRow{}).
		Where("workspace_id = ? AND user_id = ?", workspaceID, userID).
		Count(&count).Error
	return count > 0, err
}

func (r *GormRepository) ListMembers(ctx context.Context, workspaceID string) ([]Member, error) {
	out := []Member{}
	err := r.db.WithContext(ctx).
		Table("workspace_members AS wm").
		Select("wm.workspace_id, wm.user_id, u.email, COALESCE(u.username, '') AS username, u.display_name, u.avatar_url, wm.role, wm.joined_at").
		Joins("JOIN users u ON u.id = wm.user_id").
		Where("wm.workspace_id = ?", workspaceID).
		Order("wm.joined_at ASC").
		Limit(200).
		Scan(&out).Error
	return out, err
}

func (r *GormRepository) UpdateMemberRole(ctx context.Context, workspaceID, targetUserID, role string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var owners []memberRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("workspace_id = ? AND role = 'owner'", workspaceID).
			Find(&owners).Error; err != nil {
			return err
		}
		var target memberRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("workspace_id = ? AND user_id = ?", workspaceID, targetUserID).
			First(&target).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrMemberNotFound
		}
		if err != nil {
			return err
		}
		if target.Role == "owner" && role != "owner" && len(owners) <= 1 {
			return ErrCannotRemoveOwner
		}
		return tx.Model(&memberRow{}).
			Where("workspace_id = ? AND user_id = ?", workspaceID, targetUserID).
			Update("role", role).Error
	})
}

func (r *GormRepository) RemoveMember(ctx context.Context, workspaceID, targetUserID string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var owners []memberRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("workspace_id = ? AND role = 'owner'", workspaceID).
			Find(&owners).Error; err != nil {
			return err
		}
		var m memberRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("workspace_id = ? AND user_id = ?", workspaceID, targetUserID).
			First(&m).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrMemberNotFound
		}
		if err != nil {
			return err
		}
		if m.Role == "owner" && len(owners) <= 1 {
			return ErrCannotRemoveOwner
		}
		if err := tx.Where("workspace_id = ? AND user_id = ?", workspaceID, targetUserID).
			Delete(&memberRow{}).Error; err != nil {
			return err
		}
		if err := tx.Exec(`DELETE FROM voice_participants WHERE workspace_id = ? AND user_id = ?`, workspaceID, targetUserID).Error; err != nil {
			return err
		}
		if err := tx.Exec(`DELETE FROM schedule_availabilities WHERE workspace_id = ? AND user_id = ?`, workspaceID, targetUserID).Error; err != nil {
			return err
		}
		if err := tx.Exec(`DELETE FROM chat_reads WHERE workspace_id = ? AND user_id = ?`, workspaceID, targetUserID).Error; err != nil {
			return err
		}
		return tx.Exec(`UPDATE tasks SET assignee_id = NULL WHERE workspace_id = ? AND assignee_id = ?`, workspaceID, targetUserID).Error
	})
}

func (r *GormRepository) CreateInvitation(ctx context.Context, workspaceID, createdBy, email, role string, ttl time.Duration) (CreatedInvitation, error) {
	cleanEmail := strings.ToLower(strings.TrimSpace(email))
	// Open multi-use links (email == "") must never grant owner privilege (BE-07).
	if cleanEmail == "" || role != "owner" {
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

	row := invitationRow{
		WorkspaceID: workspaceID,
		CreatedBy:   createdBy,
		Email:       cleanEmail,
		TokenHash:   hash,
		Role:        role,
		ExpiresAt:   exp,
	}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		return CreatedInvitation{}, err
	}
	return CreatedInvitation{
		Invitation: Invitation{
			ID:          row.ID,
			WorkspaceID: row.WorkspaceID,
			CreatedBy:   row.CreatedBy,
			Email:       row.Email,
			Role:        row.Role,
			ExpiresAt:   row.ExpiresAt,
			AcceptedAt:  row.AcceptedAt,
			RevokedAt:   row.RevokedAt,
			CreatedAt:   row.CreatedAt,
		},
		Token: plain,
	}, nil
}

func (r *GormRepository) ListInvitations(ctx context.Context, workspaceID string) ([]Invitation, error) {
	var rows []invitationRow
	err := r.db.WithContext(ctx).
		Where("workspace_id = ?", workspaceID).
		Order("created_at DESC").
		Limit(200).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]Invitation, 0, len(rows))
	for _, row := range rows {
		out = append(out, Invitation{
			ID:          row.ID,
			WorkspaceID: row.WorkspaceID,
			CreatedBy:   row.CreatedBy,
			Email:       row.Email,
			Role:        row.Role,
			ExpiresAt:   row.ExpiresAt,
			AcceptedAt:  row.AcceptedAt,
			RevokedAt:   row.RevokedAt,
			CreatedAt:   row.CreatedAt,
		})
	}
	return out, nil
}

func (r *GormRepository) RevokeInvitation(ctx context.Context, workspaceID, invitationID string) error {
	res := r.db.WithContext(ctx).
		Model(&invitationRow{}).
		Where("id = ? AND workspace_id = ? AND revoked_at IS NULL AND (email = '' OR accepted_at IS NULL)", invitationID, workspaceID).
		Update("revoked_at", gorm.Expr("NOW()"))
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrInvitationInvalid
	}
	return nil
}

func (r *GormRepository) PreviewInvitation(ctx context.Context, plainToken string) (InvitationPreview, error) {
	hash := hashInviteToken(plainToken)
	type row struct {
		WorkspaceID          string     `gorm:"column:workspace_id"`
		WorkspaceName        string     `gorm:"column:workspace_name"`
		WorkspaceDescription string     `gorm:"column:workspace_description"`
		InviterName          string     `gorm:"column:inviter_name"`
		MemberCount          int        `gorm:"column:member_count"`
		Role                 string     `gorm:"column:role"`
		ExpiresAt            time.Time  `gorm:"column:expires_at"`
		AcceptedAt           *time.Time `gorm:"column:accepted_at"`
		RevokedAt            *time.Time `gorm:"column:revoked_at"`
	}
	var out row
	res := r.db.WithContext(ctx).Raw(`
		SELECT
			i.workspace_id,
			w.name AS workspace_name,
			w.description AS workspace_description,
			u.display_name AS inviter_name,
			(SELECT COUNT(*) FROM workspace_members wm WHERE wm.workspace_id = w.id) AS member_count,
			i.role,
			i.expires_at,
			i.accepted_at,
			i.revoked_at
		FROM invitations i
		JOIN workspaces w ON w.id = i.workspace_id
		JOIN users u ON u.id = i.created_by
		WHERE i.token_hash = ?
		LIMIT 1
	`, hash).Scan(&out)
	if res.Error != nil {
		return InvitationPreview{}, res.Error
	}
	if res.RowsAffected == 0 {
		return InvitationPreview{}, ErrInvitationInvalid
	}
	status := ClassifyInvitationStatus(out.RevokedAt, out.AcceptedAt, out.ExpiresAt, time.Now().UTC())
	return InvitationPreview{
		Status:               status,
		Valid:                status == "valid",
		WorkspaceID:          out.WorkspaceID,
		WorkspaceName:        out.WorkspaceName,
		WorkspaceDescription: out.WorkspaceDescription,
		InviterName:          out.InviterName,
		MemberCount:          out.MemberCount,
		Role:                 out.Role,
		ExpiresAt:            out.ExpiresAt,
	}, nil
}

func (r *GormRepository) AcceptInvitation(ctx context.Context, plainToken, userID, userEmail string) (Workspace, error) {
	hash := hashInviteToken(plainToken)
	var workspaceID string

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var inv invitationRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("token_hash = ?", hash).
			First(&inv).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrInvitationInvalid
		}
		if err != nil {
			return err
		}
		if inv.RevokedAt != nil || time.Now().UTC().After(inv.ExpiresAt) {
			return ErrInvitationInvalid
		}
		// Targeted email invitations remain single-use; open invite links (email == "") stay reusable until expiry or revoke.
		if inv.Email != "" {
			if inv.AcceptedAt != nil {
				return ErrInvitationInvalid
			}
			if !strings.EqualFold(inv.Email, strings.TrimSpace(userEmail)) {
				return ErrForbidden
			}
		}

		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "workspace_id"}, {Name: "user_id"}},
			DoNothing: true,
		}).Create(&memberRow{
			WorkspaceID: inv.WorkspaceID,
			UserID:      userID,
			Role:        inv.Role,
		}).Error; err != nil {
			return err
		}

		if inv.Email != "" {
			if err := tx.Model(&invitationRow{}).
				Where("id = ?", inv.ID).
				Updates(map[string]any{
					"accepted_at": gorm.Expr("NOW()"),
					"accepted_by": userID,
				}).Error; err != nil {
				return err
			}
		}
		workspaceID = inv.WorkspaceID
		return nil
	})
	if err != nil {
		return Workspace{}, err
	}
	return r.GetForUser(ctx, workspaceID, userID)
}

func hashInviteToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}
