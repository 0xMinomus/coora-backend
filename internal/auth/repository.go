package auth

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Repository interface {
	CreateUser(ctx context.Context, email, passwordHash, displayName string) (User, error)
	UpsertGoogleUser(ctx context.Context, googleSub, email, displayName, avatarURL string) (User, error)
	GetUserByEmail(ctx context.Context, email string) (User, error)
	GetUserByID(ctx context.Context, id string) (User, error)
	UpdateProfile(ctx context.Context, id, displayName, avatarURL string) (User, error)
	DeleteAccount(ctx context.Context, id string) error

	SaveRefreshToken(ctx context.Context, userID, tokenHash string, expiresAt time.Time) error
	GetRefreshToken(ctx context.Context, tokenHash string) (RefreshTokenRecord, error)
	RevokeRefreshToken(ctx context.Context, tokenHash string) error

	SaveGoogleLoginCode(ctx context.Context, userID, codeHash string, expiresAt time.Time) error
	ConsumeGoogleLoginCode(ctx context.Context, codeHash string) (User, error)
	ConsumeOAuthStateNonce(ctx context.Context, nonceHash string, expiresAt time.Time) (bool, error)
	IsUserActive(ctx context.Context, id string) (bool, error)
}

type userRow struct {
	ID           string     `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	Email        string     `gorm:"column:email;uniqueIndex"`
	PasswordHash string     `gorm:"column:password_hash"`
	GoogleSub    *string    `gorm:"column:google_sub"`
	AuthProvider string     `gorm:"column:auth_provider"`
	DisplayName  string     `gorm:"column:display_name"`
	AvatarURL    string     `gorm:"column:avatar_url"`
	DeletedAt    *time.Time `gorm:"column:deleted_at"`
	CreatedAt    time.Time  `gorm:"column:created_at"`
	UpdatedAt    time.Time  `gorm:"column:updated_at"`
}

func (userRow) TableName() string { return "users" }

func (r userRow) toDomain() User {
	provider := r.AuthProvider
	if provider == "" {
		provider = "google"
	}
	return User{
		ID:           r.ID,
		Email:        r.Email,
		PasswordHash: r.PasswordHash,
		GoogleSub:    r.GoogleSub,
		AuthProvider: provider,
		DisplayName:  r.DisplayName,
		AvatarURL:    r.AvatarURL,
		DeletedAt:    r.DeletedAt,
		CreatedAt:    r.CreatedAt,
		UpdatedAt:    r.UpdatedAt,
	}
}

type refreshTokenRow struct {
	ID        string     `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	UserID    string     `gorm:"column:user_id"`
	TokenHash string     `gorm:"column:token_hash"`
	ExpiresAt time.Time  `gorm:"column:expires_at"`
	RevokedAt *time.Time `gorm:"column:revoked_at"`
	CreatedAt time.Time  `gorm:"column:created_at"`
}

func (refreshTokenRow) TableName() string { return "refresh_tokens" }

type googleLoginCodeRow struct {
	ID        string     `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	CodeHash  string     `gorm:"column:code_hash"`
	UserID    string     `gorm:"column:user_id"`
	ExpiresAt time.Time  `gorm:"column:expires_at"`
	UsedAt    *time.Time `gorm:"column:used_at"`
	CreatedAt time.Time  `gorm:"column:created_at"`
}

func (googleLoginCodeRow) TableName() string { return "google_login_codes" }

type GormRepository struct {
	db *gorm.DB
}

func NewGormRepository(db *gorm.DB) *GormRepository {
	return &GormRepository{db: db}
}

func (r *GormRepository) CreateUser(ctx context.Context, email, passwordHash, displayName string) (User, error) {
	row := userRow{
		Email:        strings.ToLower(strings.TrimSpace(email)),
		PasswordHash: passwordHash,
		AuthProvider: "local",
		DisplayName:  strings.TrimSpace(displayName),
	}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return User{}, ErrEmailTaken
		}
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return User{}, ErrEmailTaken
		}
		return User{}, err
	}
	return row.toDomain(), nil
}

func (r *GormRepository) UpsertGoogleUser(ctx context.Context, googleSub, email, displayName, avatarURL string) (User, error) {
	normEmail := strings.ToLower(strings.TrimSpace(email))
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = strings.Split(normEmail, "@")[0]
	}

	var existing userRow
	err := r.db.WithContext(ctx).Where("google_sub = ? AND deleted_at IS NULL", googleSub).First(&existing).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return User{}, err
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = r.db.WithContext(ctx).Where("email = ? AND deleted_at IS NULL", normEmail).First(&existing).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return User{}, err
		}
	}

	if existing.ID != "" {
		err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			updates := map[string]any{
				"google_sub":    googleSub,
				"auth_provider": "google",
				"password_hash": "",
				"updated_at":    gorm.Expr("NOW()"),
			}
			if existing.DisplayName == "" && name != "" {
				updates["display_name"] = name
			}
			if avatarURL != "" && existing.AvatarURL == "" {
				updates["avatar_url"] = avatarURL
			}
			if err := tx.Model(&userRow{}).Where("id = ?", existing.ID).Updates(updates).Error; err != nil {
				return err
			}
			// Revoke pre-existing refresh tokens when migrating a legacy/unverified password account to Google Sign-In (BE-01).
			if existing.GoogleSub == nil || *existing.GoogleSub == "" {
				if err := tx.Exec(`UPDATE refresh_tokens SET revoked_at = NOW() WHERE user_id = ? AND revoked_at IS NULL`, existing.ID).Error; err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return User{}, err
		}
		return r.GetUserByID(ctx, existing.ID)
	}

	sub := googleSub
	row := userRow{
		Email:        normEmail,
		PasswordHash: "",
		GoogleSub:    &sub,
		AuthProvider: "google",
		DisplayName:  name,
		AvatarURL:    avatarURL,
	}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		return User{}, err
	}
	return row.toDomain(), nil
}

func (r *GormRepository) GetUserByEmail(ctx context.Context, email string) (User, error) {
	var row userRow
	err := r.db.WithContext(ctx).
		Where("email = ? AND deleted_at IS NULL", strings.ToLower(strings.TrimSpace(email))).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return User{}, ErrUserNotFound
	}
	if err != nil {
		return User{}, err
	}
	return row.toDomain(), nil
}

func (r *GormRepository) GetUserByID(ctx context.Context, id string) (User, error) {
	var row userRow
	err := r.db.WithContext(ctx).Where("id = ? AND deleted_at IS NULL", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return User{}, ErrUserNotFound
	}
	if err != nil {
		return User{}, err
	}
	return row.toDomain(), nil
}

func (r *GormRepository) UpdateProfile(ctx context.Context, id, displayName, avatarURL string) (User, error) {
	updates := map[string]any{
		"avatar_url": avatarURL,
		"updated_at": gorm.Expr("NOW()"),
	}
	if trimmed := strings.TrimSpace(displayName); trimmed != "" {
		updates["display_name"] = trimmed
	}
	res := r.db.WithContext(ctx).Model(&userRow{}).Where("id = ? AND deleted_at IS NULL", id).Updates(updates)
	if res.Error != nil {
		return User{}, res.Error
	}
	if res.RowsAffected == 0 {
		return User{}, ErrUserNotFound
	}
	return r.GetUserByID(ctx, id)
}

func (r *GormRepository) DeleteAccount(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var u userRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND deleted_at IS NULL", id).
			First(&u).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrUserNotFound
		}
		if err != nil {
			return err
		}

		// Prevent orphaning shared workspaces where the user is the sole owner.
		var blockedWorkspace string
		err = tx.Raw(`
			SELECT wm.workspace_id
			FROM workspace_members wm
			WHERE wm.user_id = ? AND wm.role = 'owner'
			  AND EXISTS (
				SELECT 1 FROM workspace_members m2
				WHERE m2.workspace_id = wm.workspace_id AND m2.user_id <> ?
			  )
			  AND NOT EXISTS (
				SELECT 1 FROM workspace_members o2
				WHERE o2.workspace_id = wm.workspace_id AND o2.user_id <> ? AND o2.role = 'owner'
			  )
			LIMIT 1
		`, id, id, id).Scan(&blockedWorkspace).Error
		if err != nil {
			return err
		}
		if blockedWorkspace != "" {
			return ErrLastOwner
		}

		// Delete solo workspaces where this user is the only member (children cascade cleanly).
		if err := tx.Exec(`
			DELETE FROM workspaces w
			WHERE EXISTS (
				SELECT 1 FROM workspace_members wm
				WHERE wm.workspace_id = w.id AND wm.user_id = ?
			) AND NOT EXISTS (
				SELECT 1 FROM workspace_members wm2
				WHERE wm2.workspace_id = w.id AND wm2.user_id <> ?
			)
		`, id, id).Error; err != nil {
			return err
		}

		cleanupQueries := []struct {
			sql  string
			args []any
		}{
			{"DELETE FROM workspace_members WHERE user_id = ?", []any{id}},
			{"DELETE FROM voice_participants WHERE user_id = ?", []any{id}},
			{"DELETE FROM schedule_availabilities WHERE user_id = ?", []any{id}},
			{"DELETE FROM notifications WHERE user_id = ?", []any{id}},
			{"DELETE FROM oauth_connections WHERE user_id = ?", []any{id}},
			{"DELETE FROM google_login_codes WHERE user_id = ?", []any{id}},
			{"UPDATE invitations SET revoked_at = NOW() WHERE created_by = ? AND revoked_at IS NULL", []any{id}},
			{"UPDATE refresh_tokens SET revoked_at = NOW() WHERE user_id = ? AND revoked_at IS NULL", []any{id}},
			{"UPDATE tasks SET assignee_id = NULL WHERE assignee_id = ?", []any{id}},
		}
		for _, q := range cleanupQueries {
			if err := tx.Exec(q.sql, q.args...).Error; err != nil {
				return err
			}
		}

		// Soft-delete and scrub PII while keeping historical shared workspace attribution intact ("Akun Dihapus").
		return tx.Model(&userRow{}).
			Where("id = ?", id).
			Updates(map[string]any{
				"deleted_at":    gorm.Expr("NOW()"),
				"email":         "deleted-" + id + "@deleted.coora.invalid",
				"google_sub":    nil,
				"password_hash": "",
				"auth_provider": "deleted",
				"display_name":  "Akun Dihapus",
				"avatar_url":    "",
				"updated_at":    gorm.Expr("NOW()"),
			}).Error
	})
}

func (r *GormRepository) SaveRefreshToken(ctx context.Context, userID, tokenHash string, expiresAt time.Time) error {
	row := refreshTokenRow{
		UserID:    userID,
		TokenHash: tokenHash,
		ExpiresAt: expiresAt,
	}
	return r.db.WithContext(ctx).Create(&row).Error
}

func (r *GormRepository) GetRefreshToken(ctx context.Context, tokenHash string) (RefreshTokenRecord, error) {
	var row refreshTokenRow
	err := r.db.WithContext(ctx).Where("token_hash = ?", tokenHash).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return RefreshTokenRecord{}, ErrInvalidToken
	}
	if err != nil {
		return RefreshTokenRecord{}, err
	}
	return RefreshTokenRecord{
		ID:        row.ID,
		UserID:    row.UserID,
		TokenHash: row.TokenHash,
		ExpiresAt: row.ExpiresAt,
		RevokedAt: row.RevokedAt,
		CreatedAt: row.CreatedAt,
	}, nil
}

func (r *GormRepository) RevokeRefreshToken(ctx context.Context, tokenHash string) error {
	return r.db.WithContext(ctx).
		Model(&refreshTokenRow{}).
		Where("token_hash = ? AND revoked_at IS NULL", tokenHash).
		Update("revoked_at", gorm.Expr("NOW()")).Error
}

func (r *GormRepository) SaveGoogleLoginCode(ctx context.Context, userID, codeHash string, expiresAt time.Time) error {
	row := googleLoginCodeRow{
		UserID:    userID,
		CodeHash:  codeHash,
		ExpiresAt: expiresAt,
	}
	return r.db.WithContext(ctx).Create(&row).Error
}

func (r *GormRepository) ConsumeGoogleLoginCode(ctx context.Context, codeHash string) (User, error) {
	var userID string
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row googleLoginCodeRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("code_hash = ?", codeHash).
			First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrInvalidToken
		}
		if err != nil {
			return err
		}
		if row.UsedAt != nil || time.Now().UTC().After(row.ExpiresAt) {
			return ErrInvalidToken
		}
		if err := tx.Model(&googleLoginCodeRow{}).
			Where("id = ?", row.ID).
			Update("used_at", gorm.Expr("NOW()")).Error; err != nil {
			return err
		}
		userID = row.UserID
		return nil
	})
	if err != nil {
		return User{}, err
	}
	return r.GetUserByID(ctx, userID)
}

func (r *GormRepository) ConsumeOAuthStateNonce(ctx context.Context, nonceHash string, expiresAt time.Time) (bool, error) {
	_ = r.db.WithContext(ctx).Exec(`DELETE FROM oauth_used_nonces WHERE expires_at < NOW()`).Error
	res := r.db.WithContext(ctx).Exec(
		`INSERT INTO oauth_used_nonces (nonce_hash, expires_at) VALUES (?, ?) ON CONFLICT (nonce_hash) DO NOTHING`,
		nonceHash, expiresAt.UTC(),
	)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

func (r *GormRepository) IsUserActive(ctx context.Context, id string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&userRow{}).Where("id = ? AND deleted_at IS NULL", id).Count(&count).Error
	return count > 0, err
}
