package workspace

import (
	"errors"
	"time"
)

var (
	ErrWorkspaceNotFound = errors.New("workspace not found")
	ErrForbidden         = errors.New("forbidden")
	ErrInvitationInvalid = errors.New("invitation invalid or expired")
	ErrCannotRemoveOwner = errors.New("cannot remove the last workspace owner")
	ErrMemberNotFound    = errors.New("workspace member not found")
)

type Workspace struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	CreatedBy   string    `json:"created_by"`
	Role        string    `json:"my_role,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type Member struct {
	WorkspaceID string    `json:"workspace_id"`
	UserID      string    `json:"user_id"`
	Email       string    `json:"email"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	AvatarURL   string    `json:"avatar_url"`
	Role        string    `json:"role"`
	JoinedAt    time.Time `json:"joined_at"`
}

type Invitation struct {
	ID          string     `json:"id"`
	WorkspaceID string     `json:"workspace_id"`
	CreatedBy   string     `json:"created_by"`
	Email       string     `json:"email,omitempty"`
	Role        string     `json:"role"`
	ExpiresAt   time.Time  `json:"expires_at"`
	AcceptedAt  *time.Time `json:"accepted_at,omitempty"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

type CreatedInvitation struct {
	Invitation Invitation `json:"invitation"`
	Token      string     `json:"token"`
}

// InvitationPreview holds non-sensitive public invite metadata for pre-login F-08/F-09 screens.
type InvitationPreview struct {
	Status               string    `json:"status"`
	Valid                bool      `json:"valid"`
	WorkspaceID          string    `json:"workspace_id"`
	WorkspaceName        string    `json:"workspace_name"`
	WorkspaceDescription string    `json:"workspace_description"`
	InviterName          string    `json:"inviter_name"`
	MemberCount          int       `json:"member_count"`
	Role                 string    `json:"role"`
	ExpiresAt            time.Time `json:"expires_at"`
}

// ClassifyInvitationStatus returns "revoked", "accepted", "expired", or "valid".
func ClassifyInvitationStatus(revokedAt, acceptedAt *time.Time, expiresAt, now time.Time) string {
	switch {
	case revokedAt != nil:
		return "revoked"
	case acceptedAt != nil:
		return "accepted"
	case !now.Before(expiresAt):
		return "expired"
	default:
		return "valid"
	}
}
