package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type memChatRepo struct {
	mu          sync.Mutex
	msgs        []Message
	notes       map[string]VoiceNoteAudio
	attachments map[string]AttachmentData
	reads       map[string]ReadReceipt
}

func newMemChatRepo() *memChatRepo {
	return &memChatRepo{
		notes:       make(map[string]VoiceNoteAudio),
		attachments: make(map[string]AttachmentData),
		reads:       make(map[string]ReadReceipt),
	}
}

func (m *memChatRepo) List(_ context.Context, workspaceID, channel string, limit int, _ *time.Time) ([]Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if channel == "" {
		channel = "general"
	}
	var out []Message
	for _, msg := range m.msgs {
		if msg.WorkspaceID == workspaceID && msg.Channel == channel {
			out = append(out, msg)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (m *memChatRepo) Create(ctx context.Context, workspaceID, channel, senderID, content string, replyToID *string) (Message, error) {
	return m.CreateMessage(ctx, CreateInput{
		WorkspaceID: workspaceID,
		Channel:     channel,
		SenderID:    senderID,
		MessageType: "text",
		Content:     content,
		ReplyToID:   replyToID,
	})
}

func (m *memChatRepo) CreateMessage(_ context.Context, in CreateInput) (Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	channel := in.Channel
	if channel == "" {
		channel = "general"
	}
	msgType := in.MessageType
	if msgType == "" {
		msgType = "text"
	}
	msg := Message{
		ID:           uuid.NewString(),
		WorkspaceID:  in.WorkspaceID,
		Channel:      channel,
		SenderID:     in.SenderID,
		MessageType:  msgType,
		Content:      in.Content,
		VoiceNoteID:  in.VoiceNoteID,
		AttachmentID: in.AttachmentID,
		ReplyToID:    in.ReplyToID,
		CreatedAt:    time.Now().UTC(),
	}
	if in.ReplyToID != nil && *in.ReplyToID != "" {
		found := false
		for _, existing := range m.msgs {
			if existing.WorkspaceID == in.WorkspaceID && existing.ID == *in.ReplyToID {
				found = true
				break
			}
		}
		if !found {
			return Message{}, ErrReplyTargetNotFound
		}
	}
	if msgType == "voice_note" {
		if in.VoiceNoteID == nil {
			return Message{}, ErrVoiceNoteNotFound
		}
		note, ok := m.notes[*in.VoiceNoteID]
		if !ok || note.WorkspaceID != in.WorkspaceID {
			return Message{}, ErrVoiceNoteNotFound
		}
		msg.AudioMIME = note.MimeType
		msg.AudioDurationMs = note.DurationMs
		msg.AudioURL = VoiceNoteDownloadURL(in.WorkspaceID, note.ID)
	} else if msgType == "image" || msgType == "document" || msgType == "audio" || (in.AttachmentID != nil && *in.AttachmentID != "") {
		if in.AttachmentID == nil {
			return Message{}, ErrAttachmentNotFound
		}
		att, ok := m.attachments[*in.AttachmentID]
		if !ok || att.WorkspaceID != in.WorkspaceID {
			return Message{}, ErrAttachmentNotFound
		}
		msg.MessageType = att.Kind
		msg.AttachmentName = att.FileName
		msg.AttachmentMIME = att.MimeType
		msg.AttachmentSizeBytes = att.SizeBytes
		msg.AttachmentURL = AttachmentDownloadURL(in.WorkspaceID, att.ID)
		if att.Kind == "audio" {
			msg.AudioURL = msg.AttachmentURL
			msg.AudioMIME = att.MimeType
		}
	}
	m.msgs = append(m.msgs, msg)
	return msg, nil
}

func (m *memChatRepo) Update(_ context.Context, workspaceID, messageID, senderID, content string) (Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, msg := range m.msgs {
		if msg.WorkspaceID == workspaceID && msg.ID == messageID {
			if msg.SenderID != senderID {
				return Message{}, ErrForbidden
			}
			now := time.Now().UTC()
			m.msgs[i].Content = content
			m.msgs[i].EditedAt = &now
			return m.msgs[i], nil
		}
	}
	return Message{}, ErrMessageNotFound
}

func (m *memChatRepo) Delete(_ context.Context, workspaceID, messageID, senderID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, msg := range m.msgs {
		if msg.WorkspaceID == workspaceID && msg.ID == messageID {
			if msg.SenderID != senderID {
				return ErrForbidden
			}
			m.msgs = append(m.msgs[:i], m.msgs[i+1:]...)
			if msg.VoiceNoteID != nil {
				delete(m.notes, *msg.VoiceNoteID)
			}
			if msg.AttachmentID != nil {
				delete(m.attachments, *msg.AttachmentID)
			}
			return nil
		}
	}
	return ErrMessageNotFound
}

func (m *memChatRepo) CreateVoiceNote(_ context.Context, workspaceID, uploaderID, mimeType string, durationMs int, data []byte) (VoiceNote, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := uuid.NewString()
	now := time.Now().UTC()
	m.notes[id] = VoiceNoteAudio{
		ID:          id,
		WorkspaceID: workspaceID,
		MimeType:    mimeType,
		DurationMs:  durationMs,
		SizeBytes:   len(data),
		Data:        append([]byte(nil), data...),
		CreatedAt:   now,
	}
	return VoiceNote{
		ID:          id,
		WorkspaceID: workspaceID,
		UploaderID:  uploaderID,
		AudioURL:    VoiceNoteDownloadURL(workspaceID, id),
		MimeType:    mimeType,
		DurationMs:  durationMs,
		SizeBytes:   len(data),
		CreatedAt:   now,
	}, nil
}

func (m *memChatRepo) GetVoiceNote(_ context.Context, workspaceID, voiceNoteID string) (VoiceNoteAudio, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	note, ok := m.notes[voiceNoteID]
	if !ok || note.WorkspaceID != workspaceID {
		return VoiceNoteAudio{}, ErrVoiceNoteNotFound
	}
	return note, nil
}

func (m *memChatRepo) CreateAttachment(_ context.Context, workspaceID, uploaderID, kind, fileName, mimeType string, data []byte) (Attachment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := uuid.NewString()
	now := time.Now().UTC()
	m.attachments[id] = AttachmentData{
		ID:          id,
		WorkspaceID: workspaceID,
		Kind:        kind,
		FileName:    fileName,
		MimeType:    mimeType,
		SizeBytes:   len(data),
		Data:        append([]byte(nil), data...),
		CreatedAt:   now,
	}
	return Attachment{
		ID:          id,
		WorkspaceID: workspaceID,
		UploaderID:  uploaderID,
		Kind:        kind,
		FileName:    fileName,
		FileURL:     AttachmentDownloadURL(workspaceID, id),
		MimeType:    mimeType,
		SizeBytes:   len(data),
		CreatedAt:   now,
	}, nil
}

func (m *memChatRepo) GetAttachment(_ context.Context, workspaceID, attachmentID string) (AttachmentData, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	att, ok := m.attachments[attachmentID]
	if !ok || att.WorkspaceID != workspaceID {
		return AttachmentData{}, ErrAttachmentNotFound
	}
	return att, nil
}

func (m *memChatRepo) MarkReadUpTo(_ context.Context, workspaceID, userID, messageID string) (ReadReceipt, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var msg *Message
	for i := range m.msgs {
		if m.msgs[i].WorkspaceID == workspaceID && m.msgs[i].ID == messageID {
			msg = &m.msgs[i]
			break
		}
	}
	if msg == nil {
		return ReadReceipt{}, false, ErrMessageNotFound
	}
	key := workspaceID + ":" + userID
	cur, ok := m.reads[key]
	targetAt := msg.CreatedAt.UTC()
	if !ok || targetAt.After(cur.LastReadAt) {
		rec := ReadReceipt{UserID: userID, LastReadAt: targetAt}
		m.reads[key] = rec
		return rec, true, nil
	}
	return cur, false, nil
}

func (m *memChatRepo) ListReadReceipts(_ context.Context, workspaceID string) ([]ReadReceipt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	prefix := workspaceID + ":"
	out := make([]ReadReceipt, 0)
	for k, rec := range m.reads {
		if strings.HasPrefix(k, prefix) {
			out = append(out, rec)
		}
	}
	return out, nil
}

func newAudioMultipart(t *testing.T, fieldName, fileName, contentType string, data []byte, fields map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatalf("write field %s: %v", k, err)
		}
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="`+fieldName+`"; filename="`+fileName+`"`)
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	fw, err := mw.CreatePart(h)
	if err != nil {
		t.Fatalf("create multipart file: %v", err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatalf("write file bytes: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	return &buf, mw.FormDataContentType()
}

func TestChatMessageAuthorOwnershipAndCRUD(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newMemChatRepo()
	h := NewHandler(repo, nil)
	wsID := uuid.NewString()
	actor := "user-1"

	r := gin.New()
	wsGroup := r.Group("/api/v1/workspaces/:workspaceId", func(c *gin.Context) {
		c.Set(auth.ContextUserIDKey, actor)
		c.Next()
	})
	h.RegisterRoutes(wsGroup)

	// Send message
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/messages", bytes.NewBufferString(`{"content":"Hello team"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 message, got %d", w.Code)
	}
	var created struct {
		Data Message `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if created.Data.MessageType != "text" {
		t.Fatalf("expected message_type text, got %q", created.Data.MessageType)
	}

	// Another user cannot edit/delete -> 403
	actor = "user-2"
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/workspaces/"+wsID+"/messages/"+created.Data.ID, bytes.NewBufferString(`{"content":"tamper"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 editing others message, got %d", w.Code)
	}

	// Original author edits & deletes -> 200
	actor = "user-1"
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/workspaces/"+wsID+"/messages/"+created.Data.ID, bytes.NewBufferString(`{"content":"Hello team!"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 edit message, got %d", w.Code)
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/workspaces/"+wsID+"/messages/"+created.Data.ID, nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 delete message, got %d", w.Code)
	}
}

func TestChatVoiceNotesUploadSendAndStream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newMemChatRepo()
	h := NewHandler(repo, nil)
	tm := auth.NewTokenManager("test-secret-key-32bytes-minimum!", 15*time.Minute, 24*time.Hour)
	wsID := uuid.NewString()
	actorID := uuid.NewString()
	accessTok, _, err := tm.IssueAccessToken(auth.User{ID: actorID, Email: "voice@example.com"})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	r := gin.New()
	wsGroup := r.Group("/api/v1/workspaces/:workspaceId", auth.RequireAuth(tm))
	h.RegisterRoutes(wsGroup)
	audioGroup := r.Group("/api/v1/workspaces/:workspaceId", auth.RequireAuthAllowQuery(tm))
	h.RegisterAudioRoute(audioGroup)

	// 1. Reject unsupported file MIME -> 400
	badBuf, badCT := newAudioMultipart(t, "audio", "notes.txt", "text/plain", []byte("hello world"), nil)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/voice-notes", badBuf)
	req.Header.Set("Content-Type", badCT)
	req.Header.Set("Authorization", "Bearer "+accessTok)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for text/plain audio upload, got %d: %s", w.Code, w.Body.String())
	}

	// 2. 2-step upload (audio/webm;codecs=opus -> normalized audio/webm) + JSON send
	oggBytes := []byte("OggS\x00\x02fake-opus-payload-bytes-123456")
	upBuf, upCT := newAudioMultipart(t, "audio", "clip.ogg", "audio/ogg;codecs=opus", oggBytes, map[string]string{"duration_ms": "4200"})
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/voice-notes", upBuf)
	req.Header.Set("Content-Type", upCT)
	req.Header.Set("Authorization", "Bearer "+accessTok)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 voice note upload, got %d: %s", w.Code, w.Body.String())
	}
	var uploaded struct {
		Data VoiceNote `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &uploaded)
	if uploaded.Data.MimeType != "audio/ogg" || uploaded.Data.DurationMs != 4200 || uploaded.Data.AudioURL == "" {
		t.Fatalf("unexpected voice note metadata: %+v", uploaded.Data)
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/messages", bytes.NewBufferString(`{"message_type":"voice_note","voice_note_id":"`+uploaded.Data.ID+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessTok)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 voice note message, got %d: %s", w.Code, w.Body.String())
	}
	var vnMsg struct {
		Data Message `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &vnMsg)
	if vnMsg.Data.MessageType != "voice_note" || vnMsg.Data.AudioURL != uploaded.Data.AudioURL || vnMsg.Data.AudioDurationMs != 4200 {
		t.Fatalf("unexpected voice note message: %+v", vnMsg.Data)
	}

	// 3. Stream via ?token= query param + Range seeking (supports HTML5 <audio> tags)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, uploaded.Data.AudioURL+"?token="+accessTok, nil)
	req.Header.Set("Range", "bytes=0-3")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusPartialContent || w.Body.String() != "OggS" || w.Header().Get("Content-Type") != "audio/ogg" {
		t.Fatalf("unexpected streamed voice note response: %d ct=%s body=%q", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}

	// 4. 1-step multipart directly to POST /messages/voice-note (magic-byte sniffed video/webm -> audio/webm)
	webmBytes := []byte{0x1a, 0x45, 0xdf, 0xa3, 0x93, 0x42, 0x82, 0x88}
	oneStepBuf, oneStepCT := newAudioMultipart(t, "file", "rec.webm", "video/webm", webmBytes, map[string]string{
		"channel":     "general",
		"duration_ms": "1850",
		"content":     "Voice update",
	})
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/messages/voice-note", oneStepBuf)
	req.Header.Set("Content-Type", oneStepCT)
	req.Header.Set("Authorization", "Bearer "+accessTok)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 one-step voice note message, got %d: %s", w.Code, w.Body.String())
	}
	var directMsg struct {
		Data Message `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &directMsg)
	if directMsg.Data.AudioMIME != "audio/webm" || directMsg.Data.Content != "Voice update" || directMsg.Data.AudioDurationMs != 1850 {
		t.Fatalf("unexpected one-step voice note message: %+v", directMsg.Data)
	}

	// 5. Deleting voice note message cleans up underlying audio blob -> 404
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/workspaces/"+wsID+"/messages/"+directMsg.Data.ID, nil)
	req.Header.Set("Authorization", "Bearer "+accessTok)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 delete voice note message, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, directMsg.Data.AudioURL+"?token="+accessTok, nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after voice note cleanup, got %d", w.Code)
	}

	// 6. BE-06: spoofed MIME header with HTML/non-audio magic bytes -> 400
	spoofBuf, spoofCT := newAudioMultipart(t, "audio", "evil.webm", "audio/webm", []byte("<script>alert(1)</script>"), nil)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/voice-notes", spoofBuf)
	req.Header.Set("Content-Type", spoofCT)
	req.Header.Set("Authorization", "Bearer "+accessTok)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for MIME-spoofed audio upload, got %d: %s", w.Code, w.Body.String())
	}

	// 7. BE-08: cross-workspace reply_to_id oracle blocked -> 404
	otherWS := uuid.NewString()
	_, _ = repo.Create(context.Background(), otherWS, "general", actorID, "secret", nil)
	var otherID string
	for _, m := range repo.msgs {
		if m.WorkspaceID == otherWS {
			otherID = m.ID
		}
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/messages", bytes.NewBufferString(`{"content":"hi","reply_to_id":"`+otherID+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessTok)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-workspace reply_to_id, got %d: %s", w.Code, w.Body.String())
	}
}

func TestChatPhotoDocumentAndAudioAttachments(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newMemChatRepo()
	h := NewHandler(repo, nil)
	tm := auth.NewTokenManager("test-secret-key-32bytes-minimum!", 15*time.Minute, 24*time.Hour)
	wsID := uuid.NewString()
	actorID := uuid.NewString()
	accessTok, _, _ := tm.IssueAccessToken(auth.User{ID: actorID, Email: "attach@example.com"})

	r := gin.New()
	wsGroup := r.Group("/api/v1/workspaces/:workspaceId", auth.RequireAuth(tm))
	h.RegisterRoutes(wsGroup)
	audioGroup := r.Group("/api/v1/workspaces/:workspaceId", auth.RequireAuthAllowQuery(tm))
	h.RegisterAudioRoute(audioGroup)

	// 1. Photo upload + send via 1-step POST /messages multipart
	pngBytes := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d}
	imgBuf, imgCT := newAudioMultipart(t, "file", "whiteboard.png", "image/png", pngBytes, map[string]string{"content": "Lihat papan tulis"})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/messages", imgBuf)
	req.Header.Set("Content-Type", imgCT)
	req.Header.Set("Authorization", "Bearer "+accessTok)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 image message, got %d: %s", w.Code, w.Body.String())
	}
	var imgResp struct {
		Data Message `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &imgResp)
	if imgResp.Data.MessageType != "image" || imgResp.Data.AttachmentURL == "" || imgResp.Data.AttachmentMIME != "image/png" {
		t.Fatalf("unexpected image message: %+v", imgResp.Data)
	}

	// Fetch image via ?token= query
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, imgResp.Data.AttachmentURL+"?token="+accessTok, nil))
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("expected 200 image/png download, got %d ct=%s", w.Code, w.Header().Get("Content-Type"))
	}

	// 2. Document upload (PDF) via POST /attachments -> JSON POST /messages
	pdfBytes := []byte("%PDF-1.7\n1 0 obj\n<<>>\nendobj")
	pdfBuf, pdfCT := newAudioMultipart(t, "file", "brief.pdf", "application/pdf", pdfBytes, nil)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/attachments", pdfBuf)
	req.Header.Set("Content-Type", pdfCT)
	req.Header.Set("Authorization", "Bearer "+accessTok)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 pdf upload, got %d: %s", w.Code, w.Body.String())
	}
	var attResp struct {
		Data Attachment `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &attResp)
	if attResp.Data.Kind != "document" || attResp.Data.MimeType != "application/pdf" {
		t.Fatalf("unexpected pdf attachment: %+v", attResp.Data)
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/messages", bytes.NewBufferString(`{"message_type":"document","attachment_id":"`+attResp.Data.ID+`","content":"PRD draft"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessTok)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 document message, got %d: %s", w.Code, w.Body.String())
	}

	// 3. Audio file upload (MP3 ID3) via POST /messages/attachment
	mp3Bytes := []byte("ID3\x03\x00\x00\x00\x00\x00\x00fake-mp3-frames")
	mp3Buf, mp3CT := newAudioMultipart(t, "file", "lecture.mp3", "audio/mp3", mp3Bytes, nil)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/messages/attachment", mp3Buf)
	req.Header.Set("Content-Type", mp3CT)
	req.Header.Set("Authorization", "Bearer "+accessTok)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 audio attachment message, got %d: %s", w.Code, w.Body.String())
	}
	var audResp struct {
		Data Message `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &audResp)
	if audResp.Data.MessageType != "audio" || audResp.Data.AttachmentMIME != "audio/mpeg" || audResp.Data.AudioURL == "" {
		t.Fatalf("unexpected audio attachment message: %+v", audResp.Data)
	}

	// 4. Reject SVG/HTML script attachment -> 400; invalid attachment UUID -> 400
	svgBuf, svgCT := newAudioMultipart(t, "file", "xss.svg", "image/svg+xml", []byte(`<svg onload="alert(1)"/>`), nil)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/attachments", svgBuf)
	req.Header.Set("Content-Type", svgCT)
	req.Header.Set("Authorization", "Bearer "+accessTok)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting SVG attachment, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/"+wsID+"/attachments/not-a-uuid?token="+accessTok, nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid attachment UUID, got %d", w.Code)
	}
}

func TestOversizedInlineJSONReturnsPayloadTooLargeHint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newMemChatRepo()
	h := NewHandler(repo, nil)
	tm := auth.NewTokenManager("test-secret-key-32bytes-minimum!", 15*time.Minute, 24*time.Hour)
	wsID := uuid.NewString()
	actorID := uuid.NewString()
	accessTok, _, err := tm.IssueAccessToken(auth.User{ID: actorID, Email: "hint@example.com"})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	r := gin.New()
	r.Use(httputil.MaxBodyBytesMiddleware(64 << 10))
	wsGroup := r.Group("/api/v1/workspaces/:workspaceId", auth.RequireAuth(tm))
	h.RegisterRoutes(wsGroup)

	oversized := `{"channel":"general","message_type":"text","content":"` + strings.Repeat("A", 70<<10) + `"}`
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/messages", strings.NewReader(oversized))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessTok)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "multipart/form-data") {
		t.Fatalf("expected 413 multipart hint for oversized inline JSON, got %d: %s", w.Code, w.Body.String())
	}
}

type broadcastEvent struct {
	workspaceID string
	eventType   string
	actorID     string
	payload     any
}

type stubBroadcaster struct {
	mu     sync.Mutex
	events []broadcastEvent
}

func (s *stubBroadcaster) Broadcast(workspaceID, eventType, actorID string, payload any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, broadcastEvent{
		workspaceID: workspaceID,
		eventType:   eventType,
		actorID:     actorID,
		payload:     payload,
	})
}

func TestChatReadReceiptsMonotonicIsolationAndBroadcast(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newMemChatRepo()
	hub := &stubBroadcaster{}
	h := NewHandler(repo, hub)

	ws1 := uuid.NewString()
	ws2 := uuid.NewString()
	user1 := uuid.NewString()
	user2 := uuid.NewString()
	actor := user1

	r := gin.New()
	wsGroup := r.Group("/api/v1/workspaces/:workspaceId", func(c *gin.Context) {
		c.Set(auth.ContextUserIDKey, actor)
		c.Next()
	})
	h.RegisterRoutes(wsGroup)

	t1 := time.Date(2026, 11, 27, 1, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 11, 27, 1, 5, 0, 0, time.UTC)
	msgOld := Message{ID: uuid.NewString(), WorkspaceID: ws1, Channel: "general", SenderID: user2, Content: "first", CreatedAt: t1}
	msgNew := Message{ID: uuid.NewString(), WorkspaceID: ws1, Channel: "general", SenderID: user2, Content: "second", CreatedAt: t2}
	msgOtherWS := Message{ID: uuid.NewString(), WorkspaceID: ws2, Channel: "general", SenderID: user2, Content: "other", CreatedAt: t2}
	repo.msgs = append(repo.msgs, msgOld, msgNew, msgOtherWS)

	// 1. Initial read advance on newer message -> 200 and broadcasts "receipt.updated" (not chat.*)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+ws1+"/messages/read", strings.NewReader(`{"message_id":"`+msgNew.ID+`"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 marking read, got %d: %s", w.Code, w.Body.String())
	}
	var readResp struct {
		Data ReadReceipt `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &readResp); err != nil {
		t.Fatalf("unmarshal read response: %v", err)
	}
	if readResp.Data.UserID != user1 || !readResp.Data.LastReadAt.Equal(t2) {
		t.Fatalf("unexpected read receipt: %+v", readResp.Data)
	}
	if len(hub.events) != 1 || hub.events[0].eventType != "receipt.updated" || hub.events[0].workspaceID != ws1 || hub.events[0].actorID != user1 {
		t.Fatalf("expected 1 receipt.updated broadcast, got %+v", hub.events)
	}
	if strings.HasPrefix(hub.events[0].eventType, "chat.") {
		t.Fatalf("event type must not share chat.* prefix: %q", hub.events[0].eventType)
	}

	// 2. Marking an older message must NOT move last_read_at backward or emit another broadcast
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+ws1+"/messages/read", strings.NewReader(`{"message_id":"`+msgOld.ID+`"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for older message read, got %d: %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &readResp)
	if !readResp.Data.LastReadAt.Equal(t2) {
		t.Fatalf("expected monotonic last_read_at %v, got %v", t2, readResp.Data.LastReadAt)
	}
	if len(hub.events) != 1 {
		t.Fatalf("expected no duplicate broadcast when last_read_at did not advance, got %d events", len(hub.events))
	}

	// 3. Cross-workspace message_id -> 404 without mutating state or broadcasting
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+ws1+"/messages/read", strings.NewReader(`{"message_id":"`+msgOtherWS.ID+`"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-workspace message_id, got %d: %s", w.Code, w.Body.String())
	}
	if len(hub.events) != 1 {
		t.Fatalf("expected no broadcast on 404, got %d events", len(hub.events))
	}

	// 4. Invalid UUID -> 400
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+ws1+"/messages/read", strings.NewReader(`{"message_id":"not-a-uuid"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid message_id, got %d", w.Code)
	}

	// 5. GET /messages/reads returns workspace-scoped receipts
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/"+ws1+"/messages/reads", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 listing reads, got %d: %s", w.Code, w.Body.String())
	}
	var listResp struct {
		Data []ReadReceipt `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal list reads: %v", err)
	}
	if len(listResp.Data) != 1 || listResp.Data[0].UserID != user1 || !listResp.Data[0].LastReadAt.Equal(t2) {
		t.Fatalf("unexpected reads list: %+v", listResp.Data)
	}
}
