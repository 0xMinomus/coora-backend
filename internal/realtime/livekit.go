package realtime

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrLiveKitNotConfigured = errors.New("livekit is not configured")

type VideoGrant struct {
	RoomJoin       bool   `json:"roomJoin"`
	Room           string `json:"room"`
	CanPublish     bool   `json:"canPublish"`
	CanSubscribe   bool   `json:"canSubscribe"`
	CanPublishData bool   `json:"canPublishData"`
}

type LiveKitClaims struct {
	Name  string     `json:"name,omitempty"`
	Video VideoGrant `json:"video"`
	jwt.RegisteredClaims
}

type LiveKitSigner struct {
	url       string
	apiKey    string
	apiSecret string
}

func NewLiveKitSigner(url, apiKey, apiSecret string) *LiveKitSigner {
	return &LiveKitSigner{
		url:       url,
		apiKey:    apiKey,
		apiSecret: apiSecret,
	}
}

func (s *LiveKitSigner) Configured() bool {
	return s.url != "" && s.apiKey != "" && s.apiSecret != ""
}

func (s *LiveKitSigner) URL() string {
	return s.url
}

func (s *LiveKitSigner) MintRoomToken(userID, displayName, roomName string, ttl time.Duration) (string, time.Time, error) {
	if !s.Configured() {
		return "", time.Time{}, ErrLiveKitNotConfigured
	}
	if ttl <= 0 {
		ttl = 2 * time.Hour
	}
	now := time.Now().UTC()
	exp := now.Add(ttl)
	claims := LiveKitClaims{
		Name: displayName,
		Video: VideoGrant{
			RoomJoin:       true,
			Room:           roomName,
			CanPublish:     true,
			CanSubscribe:   true,
			CanPublishData: true,
		},
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    s.apiKey,
			Subject:   userID,
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString([]byte(s.apiSecret))
	if err != nil {
		return "", time.Time{}, err
	}
	return signed, exp, nil
}

func WorkspaceRoomName(workspaceID string) string {
	return fmt.Sprintf("coora-ws-%s", workspaceID)
}

type VoiceSession struct {
	ID          string     `json:"id" gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	WorkspaceID string     `json:"workspace_id" gorm:"column:workspace_id"`
	RoomName    string     `json:"room_name" gorm:"column:room_name"`
	Status      string     `json:"status" gorm:"column:status"`
	StartedBy   string     `json:"started_by" gorm:"column:started_by"`
	StartedAt   time.Time  `json:"started_at" gorm:"column:started_at"`
	EndedAt     *time.Time `json:"ended_at,omitempty" gorm:"column:ended_at"`
}

func (VoiceSession) TableName() string { return "voice_sessions" }

type VoiceParticipant struct {
	WorkspaceID string    `json:"workspace_id"`
	UserID      string    `json:"user_id"`
	DisplayName string    `json:"display_name,omitempty"`
	JoinedAt    time.Time `json:"joined_at"`
}

type voiceParticipantRow struct {
	WorkspaceID string    `gorm:"column:workspace_id;primaryKey"`
	UserID      string    `gorm:"column:user_id;primaryKey"`
	JoinedAt    time.Time `gorm:"column:joined_at"`
}

func (voiceParticipantRow) TableName() string { return "voice_participants" }

type VoiceRepository interface {
	JoinSession(ctx context.Context, workspaceID, roomName, userID string) (VoiceSession, []VoiceParticipant, error)
	LeaveSession(ctx context.Context, workspaceID, userID string) (ended bool, participants []VoiceParticipant, err error)
	GetActiveSession(ctx context.Context, workspaceID string) (*VoiceSession, []VoiceParticipant, error)
	EndActiveSessions(ctx context.Context, workspaceID string) error
}

type GormVoiceRepository struct {
	db *gorm.DB
}

func NewGormVoiceRepository(db *gorm.DB) *GormVoiceRepository {
	return &GormVoiceRepository{db: db}
}

func (r *GormVoiceRepository) JoinSession(ctx context.Context, workspaceID, roomName, userID string) (VoiceSession, []VoiceParticipant, error) {
	sess, _, err := r.GetActiveSession(ctx, workspaceID)
	if err != nil {
		return VoiceSession{}, nil, err
	}
	if sess == nil {
		created := VoiceSession{
			WorkspaceID: workspaceID,
			RoomName:    roomName,
			Status:      "active",
			StartedBy:   userID,
		}
		if err := r.db.WithContext(ctx).Create(&created).Error; err != nil {
			return VoiceSession{}, nil, err
		}
		sess = &created
	}

	p := voiceParticipantRow{
		WorkspaceID: workspaceID,
		UserID:      userID,
	}
	if err := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "workspace_id"}, {Name: "user_id"}},
			DoUpdates: clause.Assignments(map[string]any{"joined_at": gorm.Expr("NOW()")}),
		}).
		Create(&p).Error; err != nil {
		return VoiceSession{}, nil, err
	}

	participants, err := r.listParticipants(ctx, workspaceID)
	return *sess, participants, err
}

func (r *GormVoiceRepository) LeaveSession(ctx context.Context, workspaceID, userID string) (bool, []VoiceParticipant, error) {
	if err := r.db.WithContext(ctx).
		Where("workspace_id = ? AND user_id = ?", workspaceID, userID).
		Delete(&voiceParticipantRow{}).Error; err != nil {
		return false, nil, err
	}
	participants, err := r.listParticipants(ctx, workspaceID)
	if err != nil {
		return false, nil, err
	}
	if len(participants) == 0 {
		if err := r.EndActiveSessions(ctx, workspaceID); err != nil {
			return false, nil, err
		}
		return true, participants, nil
	}
	return false, participants, nil
}

func (r *GormVoiceRepository) GetActiveSession(ctx context.Context, workspaceID string) (*VoiceSession, []VoiceParticipant, error) {
	var vs VoiceSession
	err := r.db.WithContext(ctx).
		Where("workspace_id = ? AND status = 'active'", workspaceID).
		Order("started_at DESC").
		First(&vs).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, []VoiceParticipant{}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	participants, err := r.listParticipants(ctx, workspaceID)
	if err != nil {
		return nil, nil, err
	}
	return &vs, participants, nil
}

func (r *GormVoiceRepository) EndActiveSessions(ctx context.Context, workspaceID string) error {
	if err := r.db.WithContext(ctx).
		Where("workspace_id = ?", workspaceID).
		Delete(&voiceParticipantRow{}).Error; err != nil {
		return err
	}
	return r.db.WithContext(ctx).
		Model(&VoiceSession{}).
		Where("workspace_id = ? AND status = 'active'", workspaceID).
		Updates(map[string]any{
			"status":   "ended",
			"ended_at": gorm.Expr("NOW()"),
		}).Error
}

func (r *GormVoiceRepository) listParticipants(ctx context.Context, workspaceID string) ([]VoiceParticipant, error) {
	out := []VoiceParticipant{}
	err := r.db.WithContext(ctx).
		Table("voice_participants AS vp").
		Select("vp.workspace_id, vp.user_id, u.display_name, vp.joined_at").
		Joins("JOIN users u ON u.id = vp.user_id").
		Where("vp.workspace_id = ?", workspaceID).
		Order("vp.joined_at ASC").
		Scan(&out).Error
	return out, err
}
