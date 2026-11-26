package google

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
	UpsertOAuthConnection(ctx context.Context, conn OAuthConnection) error
	GetOAuthConnection(ctx context.Context, userID string) (OAuthConnection, error)
	DeleteOAuthConnection(ctx context.Context, userID string) error

	UpsertFileLink(ctx context.Context, link FileLink) (FileLink, error)
	GetFileLink(ctx context.Context, workspaceID, linkID string) (FileLink, error)
	ListFileLinks(ctx context.Context, workspaceID string) ([]FileLink, error)
	DeleteFileLink(ctx context.Context, workspaceID, linkID string) error

	GetUserLoginIdentity(ctx context.Context, userID string) (email, authProvider string, err error)
	ConsumeOAuthStateNonce(ctx context.Context, nonceHash string, expiresAt time.Time) (bool, error)
	CreateOAuthTicket(ctx context.Context, userID string, ttl time.Duration) (string, error)
	ConsumeOAuthTicket(ctx context.Context, plainTicket string) (string, error)
}

type oauthConnRow struct {
	ID              string     `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	UserID          string     `gorm:"column:user_id"`
	Provider        string     `gorm:"column:provider"`
	GoogleEmail     string     `gorm:"column:google_email"`
	GrantedScope    string     `gorm:"column:granted_scope"`
	RefreshTokenEnc string     `gorm:"column:refresh_token_enc"`
	AccessTokenEnc  string     `gorm:"column:access_token_enc"`
	TokenExpiry     *time.Time `gorm:"column:token_expiry"`
	CreatedAt       time.Time  `gorm:"column:created_at"`
	UpdatedAt       time.Time  `gorm:"column:updated_at"`
}

func (oauthConnRow) TableName() string { return "oauth_connections" }

type fileLinkRow struct {
	ID           string    `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	WorkspaceID  string    `gorm:"column:workspace_id"`
	OwnerUserID  string    `gorm:"column:owner_user_id"`
	GoogleFileID string    `gorm:"column:google_file_id"`
	FileType     string    `gorm:"column:file_type"`
	Title        string    `gorm:"column:title"`
	MimeType     string    `gorm:"column:mime_type"`
	WebViewURL   string    `gorm:"column:web_view_url"`
	EmbedURL     string    `gorm:"column:embed_url"`
	SharedAnyone bool      `gorm:"column:shared_anyone"`
	CreatedAt    time.Time `gorm:"column:created_at"`
}

func (fileLinkRow) TableName() string { return "google_file_links" }

func (r fileLinkRow) toDomain() FileLink {
	out := FileLink{
		ID:           r.ID,
		WorkspaceID:  r.WorkspaceID,
		OwnerUserID:  r.OwnerUserID,
		GoogleFileID: r.GoogleFileID,
		FileType:     r.FileType,
		Title:        r.Title,
		MimeType:     r.MimeType,
		WebViewURL:   r.WebViewURL,
		EmbedURL:     r.EmbedURL,
		SharedAnyone: r.SharedAnyone,
		CreatedAt:    r.CreatedAt,
	}
	_, _, previewURL := BuildGoogleFileURLs(out.FileType, out.GoogleFileID)
	out.PreviewURL = previewURL
	return out
}

type GormRepository struct {
	db *gorm.DB
}

func NewGormRepository(db *gorm.DB) *GormRepository {
	return &GormRepository{db: db}
}

func (r *GormRepository) UpsertOAuthConnection(ctx context.Context, conn OAuthConnection) error {
	row := oauthConnRow{
		UserID:          conn.UserID,
		Provider:        "google",
		GoogleEmail:     conn.GoogleEmail,
		GrantedScope:    conn.GrantedScope,
		RefreshTokenEnc: conn.RefreshTokenEnc,
		AccessTokenEnc:  conn.AccessTokenEnc,
		TokenExpiry:     conn.TokenExpiry,
	}
	assignments := map[string]any{
		"google_email":     conn.GoogleEmail,
		"granted_scope":    conn.GrantedScope,
		"access_token_enc": conn.AccessTokenEnc,
		"token_expiry":     conn.TokenExpiry,
		"updated_at":       gorm.Expr("NOW()"),
	}
	if conn.RefreshTokenEnc != "" {
		assignments["refresh_token_enc"] = conn.RefreshTokenEnc
	}
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}},
			DoUpdates: clause.Assignments(assignments),
		}).
		Create(&row).Error
}

func (r *GormRepository) GetOAuthConnection(ctx context.Context, userID string) (OAuthConnection, error) {
	var row oauthConnRow
	err := r.db.WithContext(ctx).Where("user_id = ?", userID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return OAuthConnection{}, ErrNotConnected
	}
	if err != nil {
		return OAuthConnection{}, err
	}
	return OAuthConnection{
		ID:              row.ID,
		UserID:          row.UserID,
		Provider:        row.Provider,
		GoogleEmail:     row.GoogleEmail,
		GrantedScope:    row.GrantedScope,
		RefreshTokenEnc: row.RefreshTokenEnc,
		AccessTokenEnc:  row.AccessTokenEnc,
		TokenExpiry:     row.TokenExpiry,
		CreatedAt:       row.CreatedAt,
		UpdatedAt:       row.UpdatedAt,
	}, nil
}

func (r *GormRepository) DeleteOAuthConnection(ctx context.Context, userID string) error {
	return r.db.WithContext(ctx).Where("user_id = ?", userID).Delete(&oauthConnRow{}).Error
}

func (r *GormRepository) UpsertFileLink(ctx context.Context, link FileLink) (FileLink, error) {
	row := fileLinkRow{
		WorkspaceID:  link.WorkspaceID,
		OwnerUserID:  link.OwnerUserID,
		GoogleFileID: link.GoogleFileID,
		FileType:     link.FileType,
		Title:        link.Title,
		MimeType:     link.MimeType,
		WebViewURL:   link.WebViewURL,
		EmbedURL:     link.EmbedURL,
		SharedAnyone: link.SharedAnyone,
	}
	err := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "workspace_id"}, {Name: "google_file_id"}},
			DoUpdates: clause.Assignments(map[string]any{
				"title":         link.Title,
				"web_view_url":  link.WebViewURL,
				"embed_url":     link.EmbedURL,
				"shared_anyone": link.SharedAnyone,
			}),
		}).
		Create(&row).Error
	if err != nil {
		return FileLink{}, err
	}
	var saved fileLinkRow
	if err := r.db.WithContext(ctx).
		Where("workspace_id = ? AND google_file_id = ?", link.WorkspaceID, link.GoogleFileID).
		First(&saved).Error; err != nil {
		return FileLink{}, err
	}
	out := saved.toDomain()
	out.ShareError = link.ShareError
	return out, nil
}

func (r *GormRepository) ListFileLinks(ctx context.Context, workspaceID string) ([]FileLink, error) {
	var rows []fileLinkRow
	if err := r.db.WithContext(ctx).
		Where("workspace_id = ?", workspaceID).
		Order("created_at DESC").
		Limit(200).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]FileLink, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.toDomain())
	}
	return out, nil
}

func (r *GormRepository) GetFileLink(ctx context.Context, workspaceID, linkID string) (FileLink, error) {
	var row fileLinkRow
	err := r.db.WithContext(ctx).
		Where("workspace_id = ? AND id = ?", workspaceID, linkID).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return FileLink{}, ErrFileNotFound
	}
	if err != nil {
		return FileLink{}, err
	}
	return row.toDomain(), nil
}

func (r *GormRepository) DeleteFileLink(ctx context.Context, workspaceID, linkID string) error {
	res := r.db.WithContext(ctx).Where("workspace_id = ? AND id = ?", workspaceID, linkID).Delete(&fileLinkRow{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrFileNotFound
	}
	return nil
}

func (r *GormRepository) GetUserLoginIdentity(ctx context.Context, userID string) (string, string, error) {
	var row struct {
		Email        string `gorm:"column:email"`
		AuthProvider string `gorm:"column:auth_provider"`
	}
	res := r.db.WithContext(ctx).
		Raw(`SELECT email, auth_provider FROM users WHERE id = ? AND deleted_at IS NULL LIMIT 1`, userID).
		Scan(&row)
	if res.Error != nil {
		return "", "", res.Error
	}
	if res.RowsAffected == 0 {
		return "", "", ErrNotConnected
	}
	return row.Email, row.AuthProvider, nil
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

func hashTicketSecret(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

func (r *GormRepository) CreateOAuthTicket(ctx context.Context, userID string, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		ttl = 2 * time.Minute
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	plain := base64.RawURLEncoding.EncodeToString(buf)
	_ = r.db.WithContext(ctx).Exec(`DELETE FROM auth_ephemeral_tickets WHERE expires_at < NOW()`).Error
	if err := r.db.WithContext(ctx).Exec(
		`INSERT INTO auth_ephemeral_tickets (ticket_hash, purpose, user_id, expires_at) VALUES (?, 'drive_oauth', ?, ?)`,
		hashTicketSecret(plain), userID, time.Now().UTC().Add(ttl),
	).Error; err != nil {
		return "", err
	}
	return plain, nil
}

func (r *GormRepository) ConsumeOAuthTicket(ctx context.Context, plainTicket string) (string, error) {
	plainTicket = strings.TrimSpace(plainTicket)
	if plainTicket == "" {
		return "", ErrInvalidTicket
	}
	var userID string
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row struct {
			UserID    string     `gorm:"column:user_id"`
			ExpiresAt time.Time  `gorm:"column:expires_at"`
			UsedAt    *time.Time `gorm:"column:used_at"`
		}
		res := tx.Raw(
			`SELECT user_id, expires_at, used_at FROM auth_ephemeral_tickets WHERE ticket_hash = ? AND purpose = 'drive_oauth' FOR UPDATE`,
			hashTicketSecret(plainTicket),
		).Scan(&row)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 || row.UsedAt != nil || time.Now().UTC().After(row.ExpiresAt) {
			return ErrInvalidTicket
		}
		if err := tx.Exec(
			`UPDATE auth_ephemeral_tickets SET used_at = NOW() WHERE ticket_hash = ?`,
			hashTicketSecret(plainTicket),
		).Error; err != nil {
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
