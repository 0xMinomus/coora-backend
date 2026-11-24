package google

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Repository interface {
	UpsertOAuthConnection(ctx context.Context, conn OAuthConnection) error
	GetOAuthConnection(ctx context.Context, userID string) (OAuthConnection, error)
	DeleteOAuthConnection(ctx context.Context, userID string) error

	UpsertFileLink(ctx context.Context, link FileLink) (FileLink, error)
	ListFileLinks(ctx context.Context, workspaceID string) ([]FileLink, error)
	DeleteFileLink(ctx context.Context, workspaceID, linkID string) error
	ListWorkspaceMemberEmails(ctx context.Context, workspaceID string) ([]MemberShareTarget, error)
	GetUserShareEmails(ctx context.Context, userID string) (MemberShareTarget, error)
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
	if kind, ok := FileKinds[out.FileType]; ok {
		out.PreviewURL = kind.EditBase + out.GoogleFileID + "/preview"
	}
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
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]FileLink, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.toDomain())
	}
	return out, nil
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

func (r *GormRepository) ListWorkspaceMemberEmails(ctx context.Context, workspaceID string) ([]MemberShareTarget, error) {
	var out []MemberShareTarget
	err := r.db.WithContext(ctx).Raw(`
		SELECT
			wm.user_id,
			u.email AS user_email,
			COALESCE(oc.google_email, '') AS google_email
		FROM workspace_members wm
		JOIN users u ON u.id = wm.user_id
		LEFT JOIN oauth_connections oc ON oc.user_id = wm.user_id
		WHERE wm.workspace_id = ?
	`, workspaceID).Scan(&out).Error
	return out, err
}

func (r *GormRepository) GetUserShareEmails(ctx context.Context, userID string) (MemberShareTarget, error) {
	var out MemberShareTarget
	err := r.db.WithContext(ctx).Raw(`
		SELECT
			u.id AS user_id,
			u.email AS user_email,
			COALESCE(oc.google_email, '') AS google_email
		FROM users u
		LEFT JOIN oauth_connections oc ON oc.user_id = u.id
		WHERE u.id = ?
		LIMIT 1
	`, userID).Scan(&out).Error
	return out, err
}
