package chat

import (
	"bytes"
	"errors"
	"strings"
	"time"
)

const (
	MaxVoiceNoteBytes      = 5 << 20 // 5 MiB per voice note
	MaxVoiceNoteDurationMs = 600000  // 10 minutes
)

var (
	ErrMessageNotFound   = errors.New("message not found")
	ErrVoiceNoteNotFound = errors.New("voice note not found")
	ErrForbidden         = errors.New("forbidden")
	ErrInvalidAudio      = errors.New("unsupported or empty audio file")
	ErrAudioTooLarge     = errors.New("voice note exceeds maximum size of 5 MiB")
)

type Message struct {
	ID              string     `json:"id"`
	WorkspaceID     string     `json:"workspace_id"`
	Channel         string     `json:"channel"`
	SenderID        string     `json:"sender_id"`
	SenderName      string     `json:"sender_name,omitempty"`
	MessageType     string     `json:"message_type"`
	Content         string     `json:"content"`
	VoiceNoteID     *string    `json:"voice_note_id,omitempty"`
	AudioURL        string     `json:"audio_url,omitempty"`
	AudioMIME       string     `json:"audio_mime_type,omitempty"`
	AudioDurationMs int        `json:"audio_duration_ms,omitempty"`
	ReplyToID       *string    `json:"reply_to_id,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	EditedAt        *time.Time `json:"edited_at,omitempty"`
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
	WorkspaceID string
	Channel     string
	SenderID    string
	MessageType string
	Content     string
	VoiceNoteID *string
	ReplyToID   *string
}

func VoiceNoteDownloadURL(workspaceID, voiceNoteID string) string {
	if workspaceID == "" || voiceNoteID == "" {
		return ""
	}
	return "/api/v1/workspaces/" + workspaceID + "/voice-notes/" + voiceNoteID
}

// NormalizeAudioMIME validates and normalizes browser-recorded audio MIME types (stripping codecs parameters).
func NormalizeAudioMIME(raw string, data []byte) (string, bool) {
	base := strings.ToLower(strings.TrimSpace(strings.SplitN(raw, ";", 2)[0]))
	switch base {
	case "audio/webm", "video/webm":
		return "audio/webm", true
	case "audio/ogg":
		return "audio/ogg", true
	case "audio/mp4", "video/mp4", "audio/m4a", "audio/x-m4a":
		return "audio/mp4", true
	case "audio/mpeg", "audio/mp3":
		return "audio/mpeg", true
	case "audio/wav", "audio/x-wav", "audio/wave":
		return "audio/wav", true
	case "audio/aac":
		return "audio/aac", true
	case "audio/flac":
		return "audio/flac", true
	case "", "application/octet-stream":
		return sniffAudioMagic(data)
	default:
		return "", false
	}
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
	case len(data) >= 3 && string(data[:3]) == "ID3":
		return "audio/mpeg", true
	case len(data) >= 2 && data[0] == 0xff && (data[1]&0xe0) == 0xe0:
		return "audio/mpeg", true
	default:
		return "", false
	}
}
