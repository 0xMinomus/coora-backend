package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Repository interface {
	CreateUser(ctx context.Context, email, passwordHash, displayName string) (User, error)
	UpsertGoogleUser(ctx context.Context, googleSub, email, displayName, avatarURL string) (User, error)
	GetUserByEmail(ctx context.Context, email string) (User, error)
	GetUserByID(ctx context.Context, id string) (User, error)
	UpdateProfile(ctx context.Context, id string, displayName, avatarURL, username *string) (User, error)
	IsUsernameAvailable(ctx context.Context, excludeUserID, username string) (bool, error)
	DeleteAccount(ctx context.Context, id string) error

	SaveRefreshToken(ctx context.Context, userID, tokenHash, familyID string, expiresAt, familyExpiresAt time.Time) error
	ConsumeRefreshToken(ctx context.Context, tokenHash string) (RefreshTokenRecord, error)
	RevokeRefreshToken(ctx context.Context, tokenHash string) error

	SaveGoogleLoginCode(ctx context.Context, userID, codeHash, codeChallenge string, expiresAt time.Time) error
	ConsumeGoogleLoginCode(ctx context.Context, codeHash string) (User, string, error)
	ConsumeOAuthStateNonce(ctx context.Context, nonceHash string, expiresAt time.Time) (bool, error)
	CreateEphemeralTicket(ctx context.Context, purpose, userID string, ttl time.Duration) (string, error)
	ConsumeEphemeralTicket(ctx context.Context, purpose, plainTicket string) (string, error)
	IsUserActive(ctx context.Context, id string) (bool, error)
}

type userRow struct {
	ID                string     `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	Email             string     `gorm:"column:email;uniqueIndex"`
	PasswordHash      string     `gorm:"column:password_hash"`
	GoogleSub         *string    `gorm:"column:google_sub"`
	AuthProvider      string     `gorm:"column:auth_provider"`
	Username          *string    `gorm:"column:username"`
	UsernameChangedAt *time.Time `gorm:"column:username_changed_at"`
	DisplayName       string     `gorm:"column:display_name"`
	AvatarURL         string     `gorm:"column:avatar_url"`
	DeletedAt         *time.Time `gorm:"column:deleted_at"`
	CreatedAt         time.Time  `gorm:"column:created_at"`
	UpdatedAt         time.Time  `gorm:"column:updated_at"`
}

func (userRow) TableName() string { return "users" }

func (r userRow) toDomain() User {
	provider := r.AuthProvider
	if provider == "" {
		provider = "google"
	}
	uname := ""
	if r.Username != nil {
		uname = *r.Username
	}
	return User{
		ID:                r.ID,
		Email:             r.Email,
		PasswordHash:      r.PasswordHash,
		GoogleSub:         r.GoogleSub,
		AuthProvider:      provider,
		Username:          uname,
		UsernameChangedAt: r.UsernameChangedAt,
		DisplayName:       r.DisplayName,
		AvatarURL:         r.AvatarURL,
		DeletedAt:         r.DeletedAt,
		CreatedAt:         r.CreatedAt,
		UpdatedAt:         r.UpdatedAt,
	}
}

type refreshTokenRow struct {
	ID              string     `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	UserID          string     `gorm:"column:user_id"`
	TokenHash       string     `gorm:"column:token_hash"`
	FamilyID        *string    `gorm:"column:family_id"`
	ExpiresAt       time.Time  `gorm:"column:expires_at"`
	FamilyExpiresAt *time.Time `gorm:"column:family_expires_at"`
	RevokedAt       *time.Time `gorm:"column:revoked_at"`
	CreatedAt       time.Time  `gorm:"column:created_at"`
}

func (refreshTokenRow) TableName() string { return "refresh_tokens" }

type googleLoginCodeRow struct {
	ID            string     `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	CodeHash      string     `gorm:"column:code_hash"`
	UserID        string     `gorm:"column:user_id"`
	CodeChallenge string     `gorm:"column:code_challenge"`
	ExpiresAt     time.Time  `gorm:"column:expires_at"`
	UsedAt        *time.Time `gorm:"column:used_at"`
	CreatedAt     time.Time  `gorm:"column:created_at"`
}

func (googleLoginCodeRow) TableName() string { return "google_login_codes" }

type ephemeralTicketRow struct {
	TicketHash string     `gorm:"column:ticket_hash;primaryKey"`
	Purpose    string     `gorm:"column:purpose"`
	UserID     string     `gorm:"column:user_id"`
	ExpiresAt  time.Time  `gorm:"column:expires_at"`
	UsedAt     *time.Time `gorm:"column:used_at"`
	CreatedAt  time.Time  `gorm:"column:created_at"`
}

func (ephemeralTicketRow) TableName() string { return "auth_ephemeral_tickets" }

type GormRepository struct {
	db *gorm.DB
}

func NewGormRepository(db *gorm.DB) *GormRepository {
	return &GormRepository{db: db}
}

func (r *GormRepository) pickUniqueUsernameTx(tx *gorm.DB, email, excludeID string) (string, error) {
	base := baseUsernameFromEmail(email)
	candidate := base
	for i := 1; i <= 50; i++ {
		if i > 1 {
			suffix := "_" + strconv.Itoa(i)
			prefixMax := 20 - len(suffix)
			if prefixMax < 1 {
				prefixMax = 1
			}
			prefix := base
			if len(prefix) > prefixMax {
				prefix = prefix[:prefixMax]
			}
			candidate = prefix + suffix
		}
		var count int64
		q := tx.Model(&userRow{}).Where("LOWER(username) = LOWER(?) AND deleted_at IS NULL", candidate)
		if excludeID != "" {
			q = q.Where("id <> ?", excludeID)
		}
		if err := q.Count(&count).Error; err != nil {
			return "", err
		}
		if count == 0 {
			return candidate, nil
		}
	}
	buf := make([]byte, 3)
	_, _ = rand.Read(buf)
	suffix := "_" + strings.ToLower(strings.TrimRight(base64.RawURLEncoding.EncodeToString(buf), "="))
	suffix = strings.NewReplacer("-", "", "_", "_").Replace(suffix)
	if len(suffix) > 6 {
		suffix = suffix[:6]
	}
	prefix := base
	if len(prefix) > 20-len(suffix) {
		prefix = prefix[:20-len(suffix)]
	}
	return prefix + suffix, nil
}

func (r *GormRepository) CreateUser(ctx context.Context, email, passwordHash, displayName string) (User, error) {
	normEmail := strings.ToLower(strings.TrimSpace(email))
	var row userRow
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		uname, err := r.pickUniqueUsernameTx(tx, normEmail, "")
		if err != nil {
			return err
		}
		row = userRow{
			Email:        normEmail,
			PasswordHash: passwordHash,
			AuthProvider: "local",
			Username:     &uname,
			DisplayName:  strings.TrimSpace(displayName),
		}
		return tx.Create(&row).Error
	})
	if err != nil {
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
			// Keep email in sync when matching by google_sub, avoiding conflicts with existing emails.
			if normEmail != "" && !strings.EqualFold(existing.Email, normEmail) {
				var conflictCount int64
				if err := tx.Model(&userRow{}).Where("email = ? AND id <> ?", normEmail, existing.ID).Count(&conflictCount).Error; err != nil {
					return err
				}
				if conflictCount == 0 {
					updates["email"] = normEmail
				}
			}
			if existing.DisplayName == "" && name != "" {
				updates["display_name"] = name
			}
			if avatarURL != "" && existing.AvatarURL == "" {
				updates["avatar_url"] = avatarURL
			}
			if existing.Username == nil || strings.TrimSpace(*existing.Username) == "" {
				if uname, uErr := r.pickUniqueUsernameTx(tx, normEmail, existing.ID); uErr == nil {
					updates["username"] = uname
				} else {
					return uErr
				}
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
	var created userRow
	if err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		uname, uErr := r.pickUniqueUsernameTx(tx, normEmail, "")
		if uErr != nil {
			return uErr
		}
		created = userRow{
			Email:        normEmail,
			PasswordHash: "",
			GoogleSub:    &sub,
			AuthProvider: "google",
			Username:     &uname,
			DisplayName:  name,
			AvatarURL:    avatarURL,
		}
		return tx.Create(&created).Error
	}); err != nil {
		return User{}, err
	}
	return created.toDomain(), nil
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

func (r *GormRepository) IsUsernameAvailable(ctx context.Context, excludeUserID, username string) (bool, error) {
	var count int64
	q := r.db.WithContext(ctx).Model(&userRow{}).Where("LOWER(username) = LOWER(?) AND deleted_at IS NULL", username)
	if excludeUserID != "" {
		q = q.Where("id <> ?", excludeUserID)
	}
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count == 0, nil
}

func (r *GormRepository) UpdateProfile(ctx context.Context, id string, displayName, avatarURL, username *string) (User, error) {
	var updated userRow
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current userRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND deleted_at IS NULL", id).
			First(&current).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrUserNotFound
			}
			return err
		}

		updates := map[string]any{
			"updated_at": gorm.Expr("NOW()"),
		}
		if displayName != nil {
			if trimmed := strings.TrimSpace(*displayName); trimmed != "" {
				updates["display_name"] = trimmed
			}
		}
		if avatarURL != nil {
			updates["avatar_url"] = strings.TrimSpace(*avatarURL)
		}
		if username != nil {
			cleanUser := strings.ToLower(strings.TrimSpace(*username))
			currentUser := ""
			if current.Username != nil {
				currentUser = strings.ToLower(strings.TrimSpace(*current.Username))
			}
			if cleanUser != currentUser {
				var count int64
				if err := tx.Model(&userRow{}).
					Where("LOWER(username) = LOWER(?) AND id <> ? AND deleted_at IS NULL", cleanUser, id).
					Count(&count).Error; err != nil {
					return err
				}
				if count > 0 {
					return ErrUsernameTaken
				}
				updates["username"] = cleanUser
				updates["username_changed_at"] = gorm.Expr("NOW()")
			}
		}

		res := tx.Model(&updated).
			Clauses(clause.Returning{}).
			Where("id = ? AND deleted_at IS NULL", id).
			Updates(updates)
		if res.Error != nil {
			var pgErr *pgconn.PgError
			if errors.As(res.Error, &pgErr) && pgErr.Code == "23505" {
				return ErrUsernameTaken
			}
			if errors.Is(res.Error, gorm.ErrDuplicatedKey) {
				return ErrUsernameTaken
			}
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrUserNotFound
		}
		return nil
	})
	if err != nil {
		return User{}, err
	}
	return updated.toDomain(), nil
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
				"deleted_at":          gorm.Expr("NOW()"),
				"email":               "deleted-" + id + "@deleted.coora.invalid",
				"google_sub":          nil,
				"username":            nil,
				"username_changed_at": nil,
				"password_hash":       "",
				"auth_provider":       "deleted",
				"display_name":        "Akun Dihapus",
				"avatar_url":          "",
				"updated_at":          gorm.Expr("NOW()"),
			}).Error
	})
}

func (r *GormRepository) SaveRefreshToken(ctx context.Context, userID, tokenHash, familyID string, expiresAt, familyExpiresAt time.Time) error {
	if familyID == "" {
		familyID = uuid.NewString()
	}
	fExp := familyExpiresAt.UTC()
	row := refreshTokenRow{
		UserID:          userID,
		TokenHash:       tokenHash,
		FamilyID:        &familyID,
		ExpiresAt:       expiresAt.UTC(),
		FamilyExpiresAt: &fExp,
	}
	return r.db.WithContext(ctx).Create(&row).Error
}

func (r *GormRepository) ConsumeRefreshToken(ctx context.Context, tokenHash string) (RefreshTokenRecord, error) {
	var out RefreshTokenRecord
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row refreshTokenRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("token_hash = ?", tokenHash).
			First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrInvalidToken
		}
		if err != nil {
			return err
		}

		// Replay detection: a previously rotated/revoked token was reused -> revoke the whole family.
		if row.RevokedAt != nil {
			if row.FamilyID != nil && *row.FamilyID != "" {
				_ = tx.Exec(`UPDATE refresh_tokens SET revoked_at = NOW() WHERE family_id = ? AND revoked_at IS NULL`, *row.FamilyID).Error
			} else {
				_ = tx.Exec(`UPDATE refresh_tokens SET revoked_at = NOW() WHERE user_id = ? AND revoked_at IS NULL`, row.UserID).Error
			}
			return ErrInvalidToken
		}

		now := time.Now().UTC()
		if now.After(row.ExpiresAt) || (row.FamilyExpiresAt != nil && now.After(*row.FamilyExpiresAt)) {
			return ErrInvalidToken
		}

		res := tx.Model(&refreshTokenRow{}).
			Where("id = ? AND revoked_at IS NULL", row.ID).
			Update("revoked_at", gorm.Expr("NOW()"))
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrInvalidToken
		}

		famID := ""
		if row.FamilyID != nil {
			famID = *row.FamilyID
		}
		out = RefreshTokenRecord{
			ID:              row.ID,
			UserID:          row.UserID,
			TokenHash:       row.TokenHash,
			FamilyID:        famID,
			ExpiresAt:       row.ExpiresAt,
			FamilyExpiresAt: row.FamilyExpiresAt,
			RevokedAt:       row.RevokedAt,
			CreatedAt:       row.CreatedAt,
		}
		return nil
	})
	if err != nil {
		return RefreshTokenRecord{}, err
	}
	return out, nil
}

func (r *GormRepository) RevokeRefreshToken(ctx context.Context, tokenHash string) error {
	return r.db.WithContext(ctx).
		Model(&refreshTokenRow{}).
		Where("token_hash = ? AND revoked_at IS NULL", tokenHash).
		Update("revoked_at", gorm.Expr("NOW()")).Error
}

func (r *GormRepository) SaveGoogleLoginCode(ctx context.Context, userID, codeHash, codeChallenge string, expiresAt time.Time) error {
	row := googleLoginCodeRow{
		UserID:        userID,
		CodeHash:      codeHash,
		CodeChallenge: codeChallenge,
		ExpiresAt:     expiresAt,
	}
	return r.db.WithContext(ctx).Create(&row).Error
}

func (r *GormRepository) ConsumeGoogleLoginCode(ctx context.Context, codeHash string) (User, string, error) {
	var userID string
	var challenge string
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
		challenge = row.CodeChallenge
		return nil
	})
	if err != nil {
		return User{}, "", err
	}
	u, err := r.GetUserByID(ctx, userID)
	if err != nil {
		return User{}, "", err
	}
	return u, challenge, nil
}

func (r *GormRepository) CreateEphemeralTicket(ctx context.Context, purpose, userID string, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	plain := base64.RawURLEncoding.EncodeToString(buf)
	_ = r.db.WithContext(ctx).Exec(`DELETE FROM auth_ephemeral_tickets WHERE expires_at < NOW()`).Error
	row := ephemeralTicketRow{
		TicketHash: HashToken(plain),
		Purpose:    purpose,
		UserID:     userID,
		ExpiresAt:  time.Now().UTC().Add(ttl),
	}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		return "", err
	}
	return plain, nil
}

func (r *GormRepository) ConsumeEphemeralTicket(ctx context.Context, purpose, plainTicket string) (string, error) {
	plainTicket = strings.TrimSpace(plainTicket)
	if plainTicket == "" {
		return "", ErrInvalidToken
	}
	var userID string
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row ephemeralTicketRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("ticket_hash = ? AND purpose = ?", HashToken(plainTicket), purpose).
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
		if err := tx.Model(&ephemeralTicketRow{}).
			Where("ticket_hash = ?", row.TicketHash).
			Update("used_at", gorm.Expr("NOW()")).Error; err != nil {
			return err
		}
		userID = row.UserID
		return nil
	})
	if err != nil {
		return "", err
	}
	return userID, nil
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
