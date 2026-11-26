package chat

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxVoiceNoteBytes          = 5 << 20   // 5 MiB per voice note
	MaxVoiceNoteDurationMs     = 600000    // 10 minutes
	MaxWorkspaceVoiceNoteCount = 100       // max stored voice notes per workspace
	MaxWorkspaceVoiceNoteBytes = 50 << 20  // 50 MiB total stored voice notes per workspace
	MaxAttachmentBytes         = 10 << 20  // 10 MiB per photo/document/audio attachment
	MaxWorkspaceAttachCount    = 200       // max stored attachments per workspace
	MaxWorkspaceAttachBytes    = 100 << 20 // 100 MiB total stored attachments per workspace
	MaxMessageContentRunes     = 4000
	MaxChannelRunes            = 64
)

var (
	ErrMessageNotFound         = errors.New("message not found")
	ErrVoiceNoteNotFound       = errors.New("voice note not found")
	ErrAttachmentNotFound      = errors.New("attachment not found")
	ErrReplyTargetNotFound     = errors.New("reply target message not found in workspace")
	ErrVoiceNoteQuotaExceeded  = errors.New("workspace voice note storage quota exceeded")
	ErrAttachmentQuotaExceeded = errors.New("workspace attachment storage quota exceeded")
	ErrForbidden               = errors.New("forbidden")
	ErrInvalidAudio            = errors.New("unsupported or empty audio file")
	ErrAudioTooLarge           = errors.New("voice note exceeds maximum size of 5 MiB")
	ErrInvalidAttachment       = errors.New("unsupported or empty attachment file")
	ErrAttachmentTooLarge      = errors.New("attachment exceeds maximum size of 10 MiB")
)

type Message struct {
	ID                  string     `json:"id"`
	WorkspaceID         string     `json:"workspace_id"`
	Channel             string     `json:"channel"`
	SenderID            string     `json:"sender_id"`
	SenderName          string     `json:"sender_name,omitempty"`
	SenderUsername      string     `json:"sender_username,omitempty"`
	MessageType         string     `json:"message_type"`
	Content             string     `json:"content"`
	VoiceNoteID         *string    `json:"voice_note_id,omitempty"`
	AudioURL            string     `json:"audio_url,omitempty"`
	AudioMIME           string     `json:"audio_mime_type,omitempty"`
	AudioDurationMs     int        `json:"audio_duration_ms,omitempty"`
	AttachmentID        *string    `json:"attachment_id,omitempty"`
	AttachmentURL       string     `json:"attachment_url,omitempty"`
	AttachmentName      string     `json:"attachment_name,omitempty"`
	AttachmentMIME      string     `json:"attachment_mime_type,omitempty"`
	AttachmentSizeBytes int        `json:"attachment_size_bytes,omitempty"`
	ReplyToID           *string    `json:"reply_to_id,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	EditedAt            *time.Time `json:"edited_at,omitempty"`
}

type Attachment struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspace_id"`
	UploaderID  string    `json:"uploader_id"`
	Kind        string    `json:"kind"` // image | document | audio
	FileName    string    `json:"file_name"`
	FileURL     string    `json:"file_url"`
	MimeType    string    `json:"mime_type"`
	SizeBytes   int       `json:"size_bytes"`
	CreatedAt   time.Time `json:"created_at"`
}

type AttachmentData struct {
	ID          string
	WorkspaceID string
	Kind        string
	FileName    string
	MimeType    string
	SizeBytes   int
	Data        []byte
	CreatedAt   time.Time
}

type VoiceNote struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspace_id"`
	UploaderID  string    `json:"uploader_id"`
	AudioURL    string    `json:"audio_url"`
	MimeType    string    `json:"mime_type"`
	DurationMs  int       `json:"duration_ms"`
	SizeBytes   int       `json:"size_bytes"`
	CreatedAt   time.Time `json:"created_at"`
}

type VoiceNoteAudio struct {
	ID          string
	WorkspaceID string
	MimeType    string
	DurationMs  int
	SizeBytes   int
	Data        []byte
	CreatedAt   time.Time
}

type CreateInput struct {
	WorkspaceID  string
	Channel      string
	SenderID     string
	MessageType  string
	Content      string
	VoiceNoteID  *string
	AttachmentID *string
	ReplyToID    *string
}

type ReadReceipt struct {
	UserID     string    `json:"user_id"`
	LastReadAt time.Time `json:"last_read_at"`
}

func VoiceNoteDownloadURL(workspaceID, voiceNoteID string) string {
	if workspaceID == "" || voiceNoteID == "" {
		return ""
	}
	return "/api/v1/workspaces/" + workspaceID + "/voice-notes/" + voiceNoteID
}

func AttachmentDownloadURL(workspaceID, attachmentID string) string {
	if workspaceID == "" || attachmentID == "" {
		return ""
	}
	return "/api/v1/workspaces/" + workspaceID + "/attachments/" + attachmentID
}

// NormalizeAudioMIME validates and normalizes browser-recorded audio MIME types (stripping codecs parameters)
// and verifies magic bytes match the claimed audio container format.
func NormalizeAudioMIME(raw string, data []byte) (string, bool) {
	if len(data) == 0 {
		return "", false
	}
	base := strings.ToLower(strings.TrimSpace(strings.SplitN(raw, ";", 2)[0]))
	sniffed, sniffOK := sniffAudioMagic(data)
	switch base {
	case "", "application/octet-stream":
		return sniffed, sniffOK
	case "audio/webm", "video/webm", "audio/x-matroska", "video/x-matroska":
		if sniffOK && sniffed == "audio/webm" {
			return "audio/webm", true
		}
		return "", false
	case "audio/ogg", "application/ogg", "audio/opus":
		if sniffOK && sniffed == "audio/ogg" {
			return "audio/ogg", true
		}
		return "", false
	case "audio/mp4", "video/mp4", "audio/m4a", "audio/x-m4a":
		if sniffOK && sniffed == "audio/mp4" {
			return "audio/mp4", true
		}
		return "", false
	case "audio/mpeg", "audio/mp3", "audio/x-mpeg":
		if sniffOK && sniffed == "audio/mpeg" {
			return "audio/mpeg", true
		}
		return "", false
	case "audio/wav", "audio/x-wav", "audio/wave", "audio/vnd.wave":
		if sniffOK && sniffed == "audio/wav" {
			return "audio/wav", true
		}
		return "", false
	case "audio/aac", "audio/x-aac":
		if (sniffOK && sniffed == "audio/mp4") || isADTSFrame(data) || (len(data) >= 4 && string(data[:4]) == "ADIF") {
			return "audio/aac", true
		}
		return "", false
	case "audio/flac", "audio/x-flac":
		if sniffOK && sniffed == "audio/flac" {
			return "audio/flac", true
		}
		return "", false
	default:
		return "", false
	}
}

func isADTSFrame(data []byte) bool {
	return len(data) >= 2 && data[0] == 0xff && (data[1]&0xf6) == 0xf0
}

func sniffAudioMagic(data []byte) (string, bool) {
	switch {
	case len(data) >= 4 && bytes.Equal(data[:4], []byte{0x1a, 0x45, 0xdf, 0xa3}):
		return "audio/webm", true
	case len(data) >= 4 && string(data[:4]) == "OggS":
		return "audio/ogg", true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WAVE":
		return "audio/wav", true
	case len(data) >= 12 && string(data[4:8]) == "ftyp":
		return "audio/mp4", true
	case len(data) >= 4 && string(data[:4]) == "fLaC":
		return "audio/flac", true
	case len(data) >= 4 && string(data[:4]) == "ADIF":
		return "audio/aac", true
	case len(data) >= 3 && string(data[:3]) == "ID3":
		return "audio/mpeg", true
	case len(data) >= 2 && data[0] == 0xff && (data[1]&0xe0) == 0xe0:
		return "audio/mpeg", true
	default:
		return "", false
	}
}

// ValidateAttachment classifies and validates uploaded chat photos, documents, and audio files using magic bytes.
func ValidateAttachment(rawMIME, rawFileName string, data []byte) (kind, mimeType, cleanName string, ok bool) {
	if len(data) == 0 {
		return "", "", "", false
	}
	cleanName = sanitizeAttachmentFileName(rawFileName)
	ext := strings.ToLower(filepath.Ext(cleanName))
	baseMIME := strings.ToLower(strings.TrimSpace(strings.SplitN(rawMIME, ";", 2)[0]))

	// 1. Check images (JPEG, PNG, GIF, WebP). Reject SVG/HTML to avoid XSS.
	switch {
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return "image", "image/jpeg", defaultName(cleanName, "photo.jpg"), true
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}):
		return "image", "image/png", defaultName(cleanName, "photo.png"), true
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return "image", "image/gif", defaultName(cleanName, "image.gif"), true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image", "image/webp", defaultName(cleanName, "photo.webp"), true
	}

	// 2. Check audio formats.
	if audioMIME, isAudio := NormalizeAudioMIME(baseMIME, data); isAudio {
		return "audio", audioMIME, defaultName(cleanName, "audio"), true
	}

	// 3. Check documents: PDF, ZIP/OOXML, UTF-8 plain text/CSV/Markdown.
	if len(data) >= 5 && string(data[:5]) == "%PDF-" {
		return "document", "application/pdf", defaultName(cleanName, "document.pdf"), true
	}
	if len(data) >= 4 && bytes.Equal(data[:4], []byte{0x50, 0x4b, 0x03, 0x04}) {
		switch ext {
		case ".docx":
			return "document", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", cleanName, true
		case ".xlsx":
			return "document", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", cleanName, true
		case ".pptx":
			return "document", "application/vnd.openxmlformats-officedocument.presentationml.presentation", cleanName, true
		case ".zip", "":
			return "document", "application/zip", defaultName(cleanName, "archive.zip"), true
		}
	}

	// Legacy binary MS Office formats (OLE2 D0 CF 11 E0 A1 B1 1A E1)
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}) {
		switch ext {
		case ".doc":
			return "document", "application/msword", cleanName, true
		case ".xls":
			return "document", "application/vnd.ms-excel", cleanName, true
		case ".ppt":
			return "document", "application/vnd.ms-powerpoint", cleanName, true
		}
	}

	// Plain UTF-8 text documents (no NUL bytes, never served as HTML/SVG).
	if (ext == ".txt" || ext == ".csv" || ext == ".md" || ext == ".json" ||
		baseMIME == "text/plain" || baseMIME == "text/csv" || baseMIME == "text/markdown") &&
		bytes.IndexByte(data, 0) < 0 && utf8.Valid(data) {
		docMIME := "text/plain; charset=utf-8"
		if ext == ".csv" || baseMIME == "text/csv" {
			docMIME = "text/csv; charset=utf-8"
		}
		return "document", docMIME, defaultName(cleanName, "document.txt"), true
	}

	return "", "", "", false
}

func sanitizeAttachmentFileName(raw string) string {
	base := filepath.Base(strings.TrimSpace(raw))
	if base == "" || base == "." || base == "/" || base == `\` {
		return ""
	}
	var out strings.Builder
	for _, r := range base {
		if r < 0x20 || r == 0x7f || r == '"' || r == ';' || r == '\\' || r == '/' {
			continue
		}
		out.WriteRune(r)
	}
	res := strings.TrimSpace(out.String())
	if len(res) > 160 {
		res = res[:160]
	}
	return res
}

func defaultName(name, fallback string) string {
	if name != "" {
		return name
	}
	return fallback
}
