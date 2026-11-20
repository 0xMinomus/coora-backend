package realtime

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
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
	ID          string     `json:"id"`
	WorkspaceID string     `json:"workspace_id"`
	RoomName    string     `json:"room_name"`
	Status      string     `json:"status"`
	StartedBy   string     `json:"started_by"`
	StartedAt   time.Time  `json:"started_at"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
}

type VoiceRepository interface {
	EnsureActiveSession(ctx context.Context, workspaceID, roomName, startedBy string) (VoiceSession, error)
	GetActiveSession(ctx context.Context, workspaceID string) (*VoiceSession, error)
	EndActiveSessions(ctx context.Context, workspaceID string) error
}

type PostgresVoiceRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresVoiceRepository(pool *pgxpool.Pool) *PostgresVoiceRepository {
	return &PostgresVoiceRepository{pool: pool}
}

func (r *PostgresVoiceRepository) EnsureActiveSession(ctx context.Context, workspaceID, roomName, startedBy string) (VoiceSession, error) {
	existing, err := r.GetActiveSession(ctx, workspaceID)
	if err != nil {
		return VoiceSession{}, err
	}
	if existing != nil {
		return *existing, nil
	}
	var vs VoiceSession
	err = r.pool.QueryRow(ctx, `
		INSERT INTO voice_sessions (workspace_id, room_name, status, started_by)
		VALUES ($1, $2, 'active', $3)
		RETURNING id, workspace_id, room_name, status, started_by, started_at, ended_at
	`, workspaceID, roomName, startedBy).Scan(
		&vs.ID, &vs.WorkspaceID, &vs.RoomName, &vs.Status, &vs.StartedBy, &vs.StartedAt, &vs.EndedAt,
	)
	return vs, err
}

func (r *PostgresVoiceRepository) GetActiveSession(ctx context.Context, workspaceID string) (*VoiceSession, error) {
	var vs VoiceSession
	err := r.pool.QueryRow(ctx, `
		SELECT id, workspace_id, room_name, status, started_by, started_at, ended_at
		FROM voice_sessions
		WHERE workspace_id = $1 AND status = 'active'
		ORDER BY started_at DESC
		LIMIT 1
	`, workspaceID).Scan(
		&vs.ID, &vs.WorkspaceID, &vs.RoomName, &vs.Status, &vs.StartedBy, &vs.StartedAt, &vs.EndedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &vs, nil
}

func (r *PostgresVoiceRepository) EndActiveSessions(ctx context.Context, workspaceID string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE voice_sessions
		SET status = 'ended', ended_at = NOW()
		WHERE workspace_id = $1 AND status = 'active'
	`, workspaceID)
	return err
}
