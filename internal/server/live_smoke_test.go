package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/checkin"
	"github.com/0xMinomus/coora-backend/internal/config"
	"github.com/0xMinomus/coora-backend/internal/db"
	"github.com/0xMinomus/coora-backend/internal/google"
	"github.com/0xMinomus/coora-backend/internal/notification"
	"github.com/0xMinomus/coora-backend/internal/task"
	"github.com/0xMinomus/coora-backend/internal/workspace"
	"github.com/google/uuid"
)

func TestLiveSupabaseSmoke(t *testing.T) {
	if os.Getenv("RUN_LIVE_DB_TEST") != "1" {
		t.Skip("set RUN_LIVE_DB_TEST=1 to run live Supabase PostgreSQL smoke test")
	}

	// Ensure .env in repo root is picked up when running from internal/server.
	if os.Getenv("DATABASE_URL") == "" {
		_ = os.Chdir("../..")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	app, err := NewApp(ctx, cfg)
	if err != nil {
		t.Fatalf("NewApp (transaction pooler): %v", err)
	}
	gdb := app.DB
	router := app.Router
	defer func() { _ = db.Close(gdb) }()

	doReq := func(method, path, bearer string, body any) *httptest.ResponseRecorder {
		var rBody *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rBody = bytes.NewReader(b)
		} else {
			rBody = bytes.NewReader(nil)
		}
		reqCtx, reqCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer reqCancel()
		req := httptest.NewRequest(method, path, rBody).WithContext(reqCtx)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	tag := uuid.NewString()[:8]
	email1 := "smoke1-" + tag + "@coora.test"
	email2 := "smoke2-" + tag + "@coora.test"
	var user1ID, user2ID, wsID string

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		if wsID != "" {
			_ = gdb.WithContext(cleanCtx).Exec(`DELETE FROM workspaces WHERE id = ?`, wsID).Error
		}
		if user1ID != "" {
			_ = gdb.WithContext(cleanCtx).Exec(`DELETE FROM users WHERE id = ?`, user1ID).Error
		}
		if user2ID != "" {
			_ = gdb.WithContext(cleanCtx).Exec(`DELETE FROM users WHERE id = ?`, user2ID).Error
		}
	})

	// 1. Health check
	w := doReq(http.MethodGet, "/api/v1/health", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"db":"ok"`) {
		t.Fatalf("health check failed: %d %s", w.Code, w.Body.String())
	}

	// 2. Password auth disabled (Google-only) + Google user upsert & single-use login code exchange
	if !cfg.AllowPasswordAuth {
		w = doReq(http.MethodPost, "/api/v1/auth/register", "", map[string]string{
			"email": email1, "password": "Password123!", "display_name": "Should Block",
		})
		if w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for /auth/register when ALLOW_PASSWORD_AUTH=false, got %d %s", w.Code, w.Body.String())
		}
		w = doReq(http.MethodPost, "/api/v1/auth/login", "", map[string]string{
			"email": email1, "password": "Password123!",
		})
		if w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for /auth/login when ALLOW_PASSWORD_AUTH=false, got %d %s", w.Code, w.Body.String())
		}
	}

	if cfg.GoogleClientID != "" {
		w = doReq(http.MethodGet, "/api/v1/auth/google/url", "", nil)
		if w.Code != http.StatusGone {
			t.Fatalf("expected 410 for deprecated /auth/google/url, got %d %s", w.Code, w.Body.String())
		}
		w = doReq(http.MethodGet, "/api/v1/auth/google/start?redirect_to=https://coora.tech/auth/callback&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM&code_challenge_method=S256", "", nil)
		if w.Code != http.StatusFound || !strings.Contains(w.Header().Get("Location"), "accounts.google.com") {
			t.Fatalf("google login start unexpected: %d loc=%q body=%s", w.Code, w.Header().Get("Location"), w.Body.String())
		}
	}

	authRepo := auth.NewGormRepository(gdb)
	u1, err := authRepo.UpsertGoogleUser(ctx, "google-smoke-1-"+tag, email1, "Smoke Owner", "")
	if err != nil {
		t.Fatalf("UpsertGoogleUser u1 failed: %v", err)
	}
	user1ID = u1.ID
	u2, err := authRepo.UpsertGoogleUser(ctx, "google-smoke-2-"+tag, email2, "Smoke Member", "")
	if err != nil {
		t.Fatalf("UpsertGoogleUser u2 failed: %v", err)
	}
	user2ID = u2.ID

	code1 := "smoke-login-code-1-" + tag
	code2 := "smoke-login-code-2-" + tag
	exp := time.Now().UTC().Add(5 * time.Minute)
	if err := authRepo.SaveGoogleLoginCode(ctx, u1.ID, auth.HashToken(code1), "", exp); err != nil {
		t.Fatalf("SaveGoogleLoginCode 1 failed: %v", err)
	}
	if err := authRepo.SaveGoogleLoginCode(ctx, u2.ID, auth.HashToken(code2), "", exp); err != nil {
		t.Fatalf("SaveGoogleLoginCode 2 failed: %v", err)
	}

	w = doReq(http.MethodPost, "/api/v1/auth/google/exchange", "", map[string]string{"code": code1})
	if w.Code != http.StatusOK {
		t.Fatalf("google login exchange user1 failed: %d %s", w.Code, w.Body.String())
	}
	var auth1 struct {
		Data auth.AuthResult `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &auth1)

	// Login code must be single-use
	w = doReq(http.MethodPost, "/api/v1/auth/google/exchange", "", map[string]string{"code": code1})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 reusing login code, got %d %s", w.Code, w.Body.String())
	}

	w = doReq(http.MethodPost, "/api/v1/auth/google/exchange", "", map[string]string{"code": code2})
	if w.Code != http.StatusOK {
		t.Fatalf("google login exchange user2 failed: %d %s", w.Code, w.Body.String())
	}
	var auth2 struct {
		Data auth.AuthResult `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &auth2)

	// 3. /me (new account starts with empty username so /complete-profile triggers) + username update/collision + Refresh rotation
	w = doReq(http.MethodGet, "/api/v1/auth/me", auth1.Data.AccessToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"username":""`) {
		t.Fatalf("/me failed or expected empty initial username on new signup: %d %s", w.Code, w.Body.String())
	}
	customU1 := "smoke_" + tag
	w = doReq(http.MethodPatch, "/api/v1/auth/me", auth1.Data.AccessToken, map[string]string{
		"username": customU1,
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"username":"`+customU1+`"`) {
		t.Fatalf("PATCH /me username failed: %d %s", w.Code, w.Body.String())
	}
	w = doReq(http.MethodPatch, "/api/v1/auth/me", auth2.Data.AccessToken, map[string]string{
		"username": customU1,
	})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "username_taken") {
		t.Fatalf("expected 409 username_taken on live DB, got %d %s", w.Code, w.Body.String())
	}
	w = doReq(http.MethodPost, "/api/v1/auth/refresh", "", map[string]string{
		"refresh_token": auth1.Data.RefreshToken,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("refresh failed: %d %s", w.Code, w.Body.String())
	}

	// 4. Workspace + Invitation + Isolation
	w = doReq(http.MethodPost, "/api/v1/workspaces", auth1.Data.AccessToken, map[string]string{
		"name": "Smoke Space " + tag, "description": "Live DB test",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create workspace failed: %d %s", w.Code, w.Body.String())
	}
	var wsResp struct {
		Data workspace.Workspace `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &wsResp)
	wsID = wsResp.Data.ID

	// Non-member blocked
	w = doReq(http.MethodGet, "/api/v1/workspaces/"+wsID+"/tasks", auth2.Data.AccessToken, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-member, got %d", w.Code)
	}

	// Invite & accept
	w = doReq(http.MethodPost, "/api/v1/workspaces/"+wsID+"/invitations", auth1.Data.AccessToken, map[string]any{
		"email": email2, "role": "member",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create invite failed: %d %s", w.Code, w.Body.String())
	}
	var invResp struct {
		Data workspace.CreatedInvitation `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &invResp)

	// Public invite preview before login/accept (F-08)
	w = doReq(http.MethodGet, "/api/v1/invitations/preview?token="+invResp.Data.Token, "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"valid"`) || !strings.Contains(w.Body.String(), "Smoke Owner") {
		t.Fatalf("public invite preview before accept failed: %d %s", w.Code, w.Body.String())
	}

	w = doReq(http.MethodPost, "/api/v1/invitations/accept", auth2.Data.AccessToken, map[string]string{
		"token": invResp.Data.Token,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("accept invite failed: %d %s", w.Code, w.Body.String())
	}
	w = doReq(http.MethodGet, "/api/v1/workspaces/"+wsID+"/members", auth2.Data.AccessToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"username":"`+customU1+`"`) {
		t.Fatalf("members list missing custom username %q: %d %s", customU1, w.Code, w.Body.String())
	}

	// Invite preview after accept (F-09)
	w = doReq(http.MethodGet, "/api/v1/invitations/preview?token="+invResp.Data.Token, "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"accepted"`) {
		t.Fatalf("public invite preview after accept failed: %d %s", w.Code, w.Body.String())
	}

	// 5. Kanban Task CRUD + Move + Optimistic Lock
	w = doReq(http.MethodPost, "/api/v1/workspaces/"+wsID+"/tasks", auth1.Data.AccessToken, map[string]any{
		"title": "Design Schema", "priority": "high", "labels": []string{"backend", "db"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create task failed: %d %s", w.Code, w.Body.String())
	}
	var taskResp struct {
		Data task.Task `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &taskResp)

	w = doReq(http.MethodPatch, "/api/v1/workspaces/"+wsID+"/tasks/"+taskResp.Data.ID, auth2.Data.AccessToken, map[string]any{
		"status": "in_progress", "position": 1, "assignee_id": user2ID, "version": 1,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("update task failed: %d %s", w.Code, w.Body.String())
	}
	w = doReq(http.MethodPatch, "/api/v1/workspaces/"+wsID+"/tasks/"+taskResp.Data.ID, auth1.Data.AccessToken, map[string]any{
		"status": "completed", "version": 1,
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 version conflict, got %d", w.Code)
	}

	// 6. Google Docs / Sheets / Slides embedding links persisted in Supabase
	samples := []string{
		"https://docs.google.com/document/d/195j9eDD3ccgjQRttHhJPymLJUCOUjs-jmwTrekvdjFE/edit",
		"https://docs.google.com/spreadsheets/d/1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms/edit",
		"https://docs.google.com/presentation/d/1EAYk18WDjIG-zp_0vLm3CsfQh_i8eXc67n2c269yKXI/edit",
	}
	for _, sample := range samples {
		w = doReq(http.MethodPost, "/api/v1/workspaces/"+wsID+"/google/files/link", auth1.Data.AccessToken, map[string]string{
			"url_or_id": sample,
		})
		if w.Code != http.StatusCreated {
			t.Fatalf("link google file failed: %d %s", w.Code, w.Body.String())
		}
	}
	w = doReq(http.MethodGet, "/api/v1/workspaces/"+wsID+"/google/files", auth2.Data.AccessToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list google files failed: %d %s", w.Code, w.Body.String())
	}
	var linksResp struct {
		Data []google.FileLink `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &linksResp)
	if len(linksResp.Data) != 3 {
		t.Fatalf("expected 3 google file links, got %d", len(linksResp.Data))
	}
	for _, l := range linksResp.Data {
		if l.EmbedURL == "" || l.PreviewURL == "" || l.WebViewURL == "" {
			t.Fatalf("expected embed_url, preview_url, web_view_url populated: %+v", l)
		}
	}

	// 7. Verify Google OAuth config/status/ticket+start generation if configured in .env
	if cfg.GoogleClientID != "" && cfg.GoogleClientSecret != "" {
		w = doReq(http.MethodGet, "/api/v1/google/oauth/status", auth1.Data.AccessToken, nil)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"configured":true`) {
			t.Fatalf("google oauth status unexpected: %d %s", w.Code, w.Body.String())
		}
		w = doReq(http.MethodGet, "/api/v1/google/oauth/url", auth1.Data.AccessToken, nil)
		if w.Code != http.StatusGone {
			t.Fatalf("expected 410 for deprecated /google/oauth/url, got %d %s", w.Code, w.Body.String())
		}
		w = doReq(http.MethodPost, "/api/v1/google/oauth/ticket", auth1.Data.AccessToken, nil)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ticket":"`) {
			t.Fatalf("google oauth ticket unexpected: %d %s", w.Code, w.Body.String())
		}
		var tickResp struct {
			Data struct {
				StartURL string `json:"start_url"`
			} `json:"data"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &tickResp)
		w = doReq(http.MethodGet, tickResp.Data.StartURL, "", nil)
		if w.Code != http.StatusFound || !strings.Contains(w.Header().Get("Location"), "accounts.google.com") {
			t.Fatalf("google oauth start unexpected: %d loc=%q body=%s", w.Code, w.Header().Get("Location"), w.Body.String())
		}
	}

	// 8. Chat CRUD & Read Receipts on Supabase PostgreSQL
	w = doReq(http.MethodPost, "/api/v1/workspaces/"+wsID+"/messages", auth2.Data.AccessToken, map[string]string{
		"channel": "general", "content": "Working on schema",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create message failed: %d %s", w.Code, w.Body.String())
	}
	var msgResp struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &msgResp)
	if msgResp.Data.ID == "" {
		t.Fatalf("expected created message id in %s", w.Body.String())
	}
	w = doReq(http.MethodGet, "/api/v1/workspaces/"+wsID+"/messages?channel=general", auth1.Data.AccessToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Working on schema") {
		t.Fatalf("list messages failed: %d %s", w.Code, w.Body.String())
	}

	// Mark read monotonically, reject non-workspace message_id (404), and list reads
	w = doReq(http.MethodPost, "/api/v1/workspaces/"+wsID+"/messages/read", auth1.Data.AccessToken, map[string]string{
		"message_id": msgResp.Data.ID,
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), auth1.Data.User.ID) {
		t.Fatalf("mark chat read failed: %d %s", w.Code, w.Body.String())
	}
	w = doReq(http.MethodPost, "/api/v1/workspaces/"+wsID+"/messages/read", auth1.Data.AccessToken, map[string]string{
		"message_id": "00000000-0000-4000-8000-000000000999",
	})
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown message_id, got %d %s", w.Code, w.Body.String())
	}
	w = doReq(http.MethodGet, "/api/v1/workspaces/"+wsID+"/messages/reads", auth1.Data.AccessToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), auth1.Data.User.ID) {
		t.Fatalf("list chat reads failed: %d %s", w.Code, w.Body.String())
	}

	// 9. Shared Schedule + Automated Deadline Notifications + Idempotency
	start := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)
	w = doReq(http.MethodPost, "/api/v1/workspaces/"+wsID+"/schedules", auth1.Data.AccessToken, map[string]any{
		"title": "Mid-sprint Check", "starts_at": start, "ends_at": start.Add(time.Hour),
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create schedule failed: %d %s", w.Code, w.Body.String())
	}

	// Create a task due in 4 hours -> sync deadlines -> retry sync -> check unread notification -> mark read
	dueSoon := time.Now().UTC().Add(4 * time.Hour).Truncate(time.Second)
	w = doReq(http.MethodPost, "/api/v1/workspaces/"+wsID+"/tasks", auth1.Data.AccessToken, map[string]any{
		"title": "Submit Semifinal Draft", "assignee_id": user2ID, "due_at": dueSoon,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create due task failed: %d %s", w.Code, w.Body.String())
	}
	var dueTaskResp struct {
		Data task.Task `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &dueTaskResp)

	w = doReq(http.MethodPost, "/api/v1/workspaces/"+wsID+"/notifications/sync-deadlines", auth1.Data.AccessToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("sync deadlines failed: %d %s", w.Code, w.Body.String())
	}
	var sync1 struct {
		Data notification.ProcessSummary `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &sync1)
	if sync1.Data.NotificationsCreated != 1 {
		t.Fatalf("expected 1 deadline notification, got %+v", sync1.Data)
	}

	// Retry sync must skip duplicate
	w = doReq(http.MethodPost, "/api/v1/workspaces/"+wsID+"/notifications/sync-deadlines", auth1.Data.AccessToken, nil)
	var sync2 struct {
		Data notification.ProcessSummary `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &sync2)
	if sync2.Data.NotificationsCreated != 0 || sync2.Data.DuplicatesSkipped < 1 {
		t.Fatalf("expected retry to skip duplicate, got %+v", sync2.Data)
	}

	// 10. Task Progress Check-in + Blocker -> Coordinator Follow-up -> Notifications
	w = doReq(http.MethodPost, "/api/v1/workspaces/"+wsID+"/tasks/"+dueTaskResp.Data.ID+"/checkins", auth2.Data.AccessToken, map[string]any{
		"progress_percent": 50,
		"note":             "Halfway done",
		"has_blocker":      true,
		"blocker_text":     "Need dataset sample",
		"needs_help":       true,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create checkin failed: %d %s", w.Code, w.Body.String())
	}
	var chkResp struct {
		Data checkin.Checkin `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &chkResp)

	w = doReq(http.MethodGet, "/api/v1/workspaces/"+wsID+"/checkins/blockers?status=open", auth1.Data.AccessToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Need dataset sample") {
		t.Fatalf("list blockers failed: %d %s", w.Code, w.Body.String())
	}

	w = doReq(http.MethodPatch, "/api/v1/workspaces/"+wsID+"/checkins/"+chkResp.Data.ID, auth1.Data.AccessToken, map[string]string{
		"blocker_status": "resolved", "coordinator_note": "Shared sample dataset",
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"blocker_status":"resolved"`) {
		t.Fatalf("resolve blocker failed: %d %s", w.Code, w.Body.String())
	}

	// User2 should have unread notifications (assigned + deadline + blocker_resolved)
	w = doReq(http.MethodGet, "/api/v1/notifications?unread_only=true", auth2.Data.AccessToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"unread_count":`) {
		t.Fatalf("list user2 notifications failed: %d %s", w.Code, w.Body.String())
	}
	w = doReq(http.MethodPost, "/api/v1/notifications/read-all", auth2.Data.AccessToken, map[string]string{"workspace_id": wsID})
	if w.Code != http.StatusOK {
		t.Fatalf("read-all notifications failed: %d %s", w.Code, w.Body.String())
	}

	// 11. Realtime endpoints (voice active & online users) + F-03 Beranda Home summary & ?assignee_id=me
	w = doReq(http.MethodGet, "/api/v1/workspaces/"+wsID+"/tasks?assignee_id=me", auth2.Data.AccessToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Submit Semifinal Draft") {
		t.Fatalf("tasks?assignee_id=me failed: %d %s", w.Code, w.Body.String())
	}
	w = doReq(http.MethodGet, "/api/v1/home", auth2.Data.AccessToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Submit Semifinal Draft") || !strings.Contains(w.Body.String(), "Smoke Space "+tag) {
		t.Fatalf("home summary failed: %d %s", w.Code, w.Body.String())
	}
	w = doReq(http.MethodGet, "/api/v1/workspaces/"+wsID+"/voice/active", auth1.Data.AccessToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("voice/active failed: %d %s", w.Code, w.Body.String())
	}
	w = doReq(http.MethodGet, "/api/v1/workspaces/"+wsID+"/ws/online", auth1.Data.AccessToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("ws/online failed: %d %s", w.Code, w.Body.String())
	}
	w = doReq(http.MethodPost, "/api/v1/auth/ws-ticket", auth1.Data.AccessToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ticket":"`) {
		t.Fatalf("auth/ws-ticket failed: %d %s", w.Code, w.Body.String())
	}
	w = doReq(http.MethodGet, "/api/v1/notifications/push/vapid-public-key", auth1.Data.AccessToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"public_key":"`) {
		t.Fatalf("notifications/push/vapid-public-key failed: %d %s", w.Code, w.Body.String())
	}
}
