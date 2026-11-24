package google

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

const DriveFileScope = "https://www.googleapis.com/auth/drive.file"

var (
	ErrNotConfigured     = errors.New("google OAuth is not configured on the server")
	ErrNotConnected      = errors.New("google account is not connected for this user")
	ErrInsufficientScope = errors.New("google account did not grant drive.file scope")
	ErrFileNotFound      = errors.New("google file link not found")
	ErrInvalidFileType   = errors.New("file type must be doc, sheet, or slide")
	ErrInvalidGoogleURL  = errors.New("could not extract Google file ID from URL or input")
)

type FileKind struct {
	Mime     string
	EditBase string
}

var FileKinds = map[string]FileKind{
	"doc":   {Mime: "application/vnd.google-apps.document", EditBase: "https://docs.google.com/document/d/"},
	"sheet": {Mime: "application/vnd.google-apps.spreadsheet", EditBase: "https://docs.google.com/spreadsheets/d/"},
	"slide": {Mime: "application/vnd.google-apps.presentation", EditBase: "https://docs.google.com/presentation/d/"},
}

type OAuthConnection struct {
	ID              string
	UserID          string
	Provider        string
	GoogleEmail     string
	GrantedScope    string
	RefreshTokenEnc string
	AccessTokenEnc  string
	TokenExpiry     *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type OAuthStatus struct {
	Configured    bool   `json:"configured"`
	Authorized    bool   `json:"authorized"`
	GoogleEmail   string `json:"google_email,omitempty"`
	GrantedScope  string `json:"granted_scope,omitempty"`
	HasDriveScope bool   `json:"has_drive_scope"`
	RedirectURL   string `json:"redirect_url,omitempty"`
}

type FileLink struct {
	ID           string    `json:"id"`
	WorkspaceID  string    `json:"workspace_id"`
	OwnerUserID  string    `json:"owner_user_id"`
	GoogleFileID string    `json:"google_file_id"`
	FileType     string    `json:"file_type"`
	Title        string    `json:"title"`
	MimeType     string    `json:"mime_type"`
	WebViewURL   string    `json:"web_view_url"`
	EmbedURL     string    `json:"embed_url"`
	PreviewURL   string    `json:"preview_url"`
	SharedAnyone bool      `json:"shared_anyone"`
	ShareError   string    `json:"share_error,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// MemberShareTarget holds candidate Google emails for sharing Drive files per workspace member.
type MemberShareTarget struct {
	UserID      string `gorm:"column:user_id"`
	UserEmail   string `gorm:"column:user_email"`
	GoogleEmail string `gorm:"column:google_email"`
}

var (
	docURLPattern   = regexp.MustCompile(`docs\.google\.com/document/d/([a-zA-Z0-9_-]+)`)
	sheetURLPattern = regexp.MustCompile(`docs\.google\.com/spreadsheets/d/([a-zA-Z0-9_-]+)`)
	slideURLPattern = regexp.MustCompile(`docs\.google\.com/presentation/d/([a-zA-Z0-9_-]+)`)
	driveURLPattern = regexp.MustCompile(`drive\.google\.com/file/d/([a-zA-Z0-9_-]+)`)
	rawIDPattern    = regexp.MustCompile(`^[a-zA-Z0-9_-]{10,}$`)
)

// ParseGoogleFileRef extracts fileID and inferred fileType (doc|sheet|slide) from a URL or raw ID.
func ParseGoogleFileRef(rawURLOrID, explicitType string) (fileID string, fileType string, err error) {
	input := strings.TrimSpace(rawURLOrID)
	explicitType = strings.ToLower(strings.TrimSpace(explicitType))

	if m := docURLPattern.FindStringSubmatch(input); len(m) == 2 {
		return m[1], "doc", nil
	}
	if m := sheetURLPattern.FindStringSubmatch(input); len(m) == 2 {
		return m[1], "sheet", nil
	}
	if m := slideURLPattern.FindStringSubmatch(input); len(m) == 2 {
		return m[1], "slide", nil
	}
	if m := driveURLPattern.FindStringSubmatch(input); len(m) == 2 {
		if _, ok := FileKinds[explicitType]; !ok {
			return "", "", ErrInvalidFileType
		}
		return m[1], explicitType, nil
	}
	if rawIDPattern.MatchString(input) {
		if _, ok := FileKinds[explicitType]; !ok {
			return "", "", ErrInvalidFileType
		}
		return input, explicitType, nil
	}
	return "", "", ErrInvalidGoogleURL
}
