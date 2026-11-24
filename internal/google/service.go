package google

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type ServiceConfig struct {
	ClientID     string
	ClientSecret string
	RedirectURL  string
	StateSecret  []byte
	TokenEncKey  []byte
	AuthBaseURL  string // default https://accounts.google.com/o/oauth2/v2/auth
	OAuthBaseURL string // default https://oauth2.googleapis.com
	APIBaseURL   string // default https://www.googleapis.com
}

type Service struct {
	cfg  ServiceConfig
	repo Repository
	http *http.Client
}

func NewService(cfg ServiceConfig, repo Repository) *Service {
	if cfg.AuthBaseURL == "" {
		cfg.AuthBaseURL = "https://accounts.google.com/o/oauth2/v2/auth"
	}
	if cfg.OAuthBaseURL == "" {
		cfg.OAuthBaseURL = "https://oauth2.googleapis.com"
	}
	if cfg.APIBaseURL == "" {
		cfg.APIBaseURL = "https://www.googleapis.com"
	}
	return &Service{
		cfg:  cfg,
		repo: repo,
		http: &http.Client{Timeout: 25 * time.Second},
	}
}

func (s *Service) Configured() bool {
	return s.cfg.ClientID != "" && s.cfg.ClientSecret != ""
}

func (s *Service) BuildAuthURL(userID string) (string, error) {
	if !s.Configured() {
		return "", ErrNotConfigured
	}
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	exp := time.Now().UTC().Add(10 * time.Minute).Unix()
	payload := fmt.Sprintf("%s|%d|%s", userID, exp, base64.RawURLEncoding.EncodeToString(nonce))
	state := signState(s.cfg.StateSecret, payload)

	q := url.Values{
		"client_id":     {s.cfg.ClientID},
		"redirect_uri":  {s.cfg.RedirectURL},
		"response_type": {"code"},
		"scope":         {"openid email " + DriveFileScope},
		"access_type":   {"offline"},
		"prompt":        {"consent"},
		"state":         {state},
	}
	return s.cfg.AuthBaseURL + "?" + q.Encode(), nil
}

func (s *Service) HandleCallback(ctx context.Context, code, state string) (string, error) {
	if !s.Configured() {
		return "", ErrNotConfigured
	}
	payload, ok := verifyState(s.cfg.StateSecret, state)
	if !ok {
		return "", errors.New("invalid OAuth state signature")
	}
	parts := strings.Split(payload, "|")
	if len(parts) != 3 {
		return "", errors.New("malformed OAuth state payload")
	}
	userID := parts[0]
	expUnix, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().UTC().Unix() > expUnix {
		return "", errors.New("expired OAuth state")
	}

	var tokenResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		Scope        string `json:"scope"`
	}
	if err := s.postForm(ctx, s.cfg.OAuthBaseURL+"/token", url.Values{
		"code":          {code},
		"client_id":     {s.cfg.ClientID},
		"client_secret": {s.cfg.ClientSecret},
		"redirect_uri":  {s.cfg.RedirectURL},
		"grant_type":    {"authorization_code"},
	}, &tokenResp); err != nil {
		return "", err
	}

	email := s.fetchEmail(ctx, tokenResp.AccessToken)
	refreshEnc, err := encryptToken(s.cfg.TokenEncKey, tokenResp.RefreshToken)
	if err != nil {
		return "", err
	}
	accessEnc, err := encryptToken(s.cfg.TokenEncKey, tokenResp.AccessToken)
	if err != nil {
		return "", err
	}
	exp := time.Now().UTC().Add(time.Duration(tokenResp.ExpiresIn) * time.Second)
	if err := s.repo.UpsertOAuthConnection(ctx, OAuthConnection{
		UserID:          userID,
		GoogleEmail:     email,
		GrantedScope:    tokenResp.Scope,
		RefreshTokenEnc: refreshEnc,
		AccessTokenEnc:  accessEnc,
		TokenExpiry:     &exp,
	}); err != nil {
		return "", err
	}
	return userID, nil
}

func (s *Service) Status(ctx context.Context, userID string) (OAuthStatus, error) {
	st := OAuthStatus{
		Configured:  s.Configured(),
		RedirectURL: s.cfg.RedirectURL,
	}
	conn, err := s.repo.GetOAuthConnection(ctx, userID)
	if err != nil {
		if errors.Is(err, ErrNotConnected) {
			return st, nil
		}
		return st, err
	}
	st.Authorized = conn.RefreshTokenEnc != ""
	st.GoogleEmail = conn.GoogleEmail
	st.GrantedScope = conn.GrantedScope
	st.HasDriveScope = conn.GrantedScope == "" || strings.Contains(conn.GrantedScope, DriveFileScope)
	return st, nil
}

func (s *Service) Disconnect(ctx context.Context, userID string) error {
	return s.repo.DeleteOAuthConnection(ctx, userID)
}

func (s *Service) CreateWorkspaceFile(ctx context.Context, workspaceID, userID, title, fileType, shareRole string) (FileLink, error) {
	if !s.Configured() {
		return FileLink{}, ErrNotConfigured
	}
	fileType = strings.ToLower(strings.TrimSpace(fileType))
	if fileType == "" {
		fileType = "doc"
	}
	kind, ok := FileKinds[fileType]
	if !ok {
		return FileLink{}, ErrInvalidFileType
	}
	if shareRole != "reader" {
		shareRole = "writer"
	}

	token, conn, err := s.validAccessTokenWithConn(ctx, userID)
	if err != nil {
		return FileLink{}, err
	}

	raw, err := s.googleJSON(ctx, token, http.MethodPost,
		s.cfg.APIBaseURL+"/drive/v3/files?fields=id,name,webViewLink",
		map[string]any{"name": strings.TrimSpace(title), "mimeType": kind.Mime},
	)
	if err != nil {
		return FileLink{}, err
	}
	var created struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		WebViewLink string `json:"webViewLink"`
	}
	if err := json.Unmarshal(raw, &created); err != nil || created.ID == "" {
		return FileLink{}, errors.New("google files.create response missing id")
	}

	// Share strictly per workspace member email (type=user) instead of type=anyone so Docs identifies users by Google account and avoids "Anonymous" editors.
	var shareErr error
	targets, listErr := s.repo.ListWorkspaceMemberEmails(ctx, workspaceID)
	if listErr != nil {
		shareErr = listErr
	} else {
		emails := collectShareEmails(targets, userID, conn.GoogleEmail)
		shareErr = s.shareFileWithEmails(ctx, token, created.ID, shareRole, emails)
	}

	editURL := kind.EditBase + created.ID + "/edit"
	viewURL := created.WebViewLink
	if viewURL == "" {
		viewURL = editURL
	}
	link := FileLink{
		WorkspaceID:  workspaceID,
		OwnerUserID:  userID,
		GoogleFileID: created.ID,
		FileType:     fileType,
		Title:        created.Name,
		MimeType:     kind.Mime,
		WebViewURL:   viewURL,
		EmbedURL:     editURL,
		SharedAnyone: false,
	}
	if shareErr != nil {
		link.ShareError = shareErr.Error()
	}
	return s.repo.UpsertFileLink(ctx, link)
}

func (s *Service) LinkExistingFile(ctx context.Context, workspaceID, userID, urlOrID, fileType, title string) (FileLink, error) {
	fileID, inferredType, err := ParseGoogleFileRef(urlOrID, fileType)
	if err != nil {
		return FileLink{}, err
	}
	kind := FileKinds[inferredType]
	editURL := kind.EditBase + fileID + "/edit"
	if strings.TrimSpace(title) == "" {
		title = "Google " + strings.ToUpper(inferredType[:1]) + inferredType[1:]
	}
	saved, err := s.repo.UpsertFileLink(ctx, FileLink{
		WorkspaceID:  workspaceID,
		OwnerUserID:  userID,
		GoogleFileID: fileID,
		FileType:     inferredType,
		Title:        strings.TrimSpace(title),
		MimeType:     kind.Mime,
		WebViewURL:   editURL,
		EmbedURL:     editURL,
		SharedAnyone: false,
	})
	if err != nil {
		return FileLink{}, err
	}
	if token, conn, err := s.validAccessTokenWithConn(ctx, userID); err == nil {
		if targets, listErr := s.repo.ListWorkspaceMemberEmails(ctx, workspaceID); listErr == nil {
			_ = s.shareFileWithEmails(ctx, token, fileID, "writer", collectShareEmails(targets, userID, conn.GoogleEmail))
		}
	}
	return saved, nil
}

// ShareWorkspaceFilesWithMember grants best-effort per-user Google Drive editor access to existing workspace files for a newly joined member.
func (s *Service) ShareWorkspaceFilesWithMember(ctx context.Context, workspaceID, memberUserID, memberEmail string) {
	if !s.Configured() {
		return
	}
	links, err := s.repo.ListFileLinks(ctx, workspaceID)
	if err != nil || len(links) == 0 {
		return
	}
	target, err := s.repo.GetUserShareEmails(ctx, memberUserID)
	if err != nil {
		target = MemberShareTarget{UserID: memberUserID, UserEmail: memberEmail}
	} else if target.UserEmail == "" {
		target.UserEmail = memberEmail
	}
	emails := collectShareEmails([]MemberShareTarget{target}, "", "")
	if len(emails) == 0 {
		return
	}
	for _, link := range links {
		if link.OwnerUserID == "" || link.OwnerUserID == memberUserID {
			continue
		}
		token, conn, err := s.validAccessTokenWithConn(ctx, link.OwnerUserID)
		if err != nil {
			continue
		}
		filtered := collectShareEmails([]MemberShareTarget{target}, link.OwnerUserID, conn.GoogleEmail)
		_ = s.shareFileWithEmails(ctx, token, link.GoogleFileID, "writer", filtered)
	}
}

func (s *Service) ListFiles(ctx context.Context, workspaceID string) ([]FileLink, error) {
	return s.repo.ListFileLinks(ctx, workspaceID)
}

func (s *Service) DeleteFileLink(ctx context.Context, workspaceID, linkID string) error {
	return s.repo.DeleteFileLink(ctx, workspaceID, linkID)
}

func (s *Service) validAccessToken(ctx context.Context, userID string) (string, error) {
	tok, _, err := s.validAccessTokenWithConn(ctx, userID)
	return tok, err
}

func (s *Service) validAccessTokenWithConn(ctx context.Context, userID string) (string, OAuthConnection, error) {
	conn, err := s.repo.GetOAuthConnection(ctx, userID)
	if err != nil {
		return "", OAuthConnection{}, err
	}
	if conn.GrantedScope != "" && !strings.Contains(conn.GrantedScope, DriveFileScope) {
		return "", conn, ErrInsufficientScope
	}
	if conn.AccessTokenEnc != "" && conn.TokenExpiry != nil && time.Now().UTC().Before(conn.TokenExpiry.Add(-60*time.Second)) {
		if access, err := decryptToken(s.cfg.TokenEncKey, conn.AccessTokenEnc); err == nil && access != "" {
			return access, conn, nil
		}
	}
	refresh, err := decryptToken(s.cfg.TokenEncKey, conn.RefreshTokenEnc)
	if err != nil || refresh == "" {
		return "", conn, ErrNotConnected
	}

	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := s.postForm(ctx, s.cfg.OAuthBaseURL+"/token", url.Values{
		"client_id":     {s.cfg.ClientID},
		"client_secret": {s.cfg.ClientSecret},
		"refresh_token": {refresh},
		"grant_type":    {"refresh_token"},
	}, &out); err != nil {
		return "", conn, fmt.Errorf("refresh google token: %w", err)
	}
	accessEnc, err := encryptToken(s.cfg.TokenEncKey, out.AccessToken)
	if err != nil {
		return "", conn, err
	}
	exp := time.Now().UTC().Add(time.Duration(out.ExpiresIn) * time.Second)
	conn.AccessTokenEnc = accessEnc
	conn.TokenExpiry = &exp
	_ = s.repo.UpsertOAuthConnection(ctx, conn)
	return out.AccessToken, conn, nil
}

func isValidGoogleShareEmail(email string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	return email != "" && strings.Contains(email, "@") && !strings.HasSuffix(email, "@coora.invalid")
}

func collectShareEmails(targets []MemberShareTarget, excludeUserID, excludeEmail string) []string {
	seen := make(map[string]struct{}, len(targets)*2)
	excluded := strings.ToLower(strings.TrimSpace(excludeEmail))
	if excluded != "" {
		seen[excluded] = struct{}{}
	}
	var out []string
	for _, t := range targets {
		if excludeUserID != "" && t.UserID == excludeUserID {
			continue
		}
		for _, candidate := range []string{t.GoogleEmail, t.UserEmail} {
			clean := strings.TrimSpace(candidate)
			lower := strings.ToLower(clean)
			if !isValidGoogleShareEmail(lower) {
				continue
			}
			if _, ok := seen[lower]; ok {
				continue
			}
			seen[lower] = struct{}{}
			out = append(out, clean)
		}
	}
	return out
}

func (s *Service) shareFileWithEmails(ctx context.Context, token, fileID, shareRole string, emails []string) error {
	var errs []string
	endpoint := s.cfg.APIBaseURL + "/drive/v3/files/" + url.PathEscape(fileID) + "/permissions?sendNotificationEmail=false"
	for _, email := range emails {
		_, err := s.googleJSON(ctx, token, http.MethodPost, endpoint, map[string]any{
			"type":         "user",
			"role":         shareRole,
			"emailAddress": email,
		})
		if err != nil {
			errs = append(errs, email+": "+err.Error())
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func (s *Service) postForm(ctx context.Context, endpoint string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("google oauth HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.Unmarshal(body, out)
}

func (s *Service) googleJSON(ctx context.Context, token, method, endpoint string, in any) ([]byte, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = strings.NewReader(string(b))
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return raw, fmt.Errorf("Drive API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}

func (s *Service) fetchEmail(ctx context.Context, accessToken string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://openidconnect.googleapis.com/v1/userinfo", nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := s.http.Do(req)
	if err != nil || resp.StatusCode/100 != 2 {
		return ""
	}
	defer resp.Body.Close()
	var out struct {
		Email string `json:"email"`
	}
	if json.NewDecoder(resp.Body).Decode(&out) != nil {
		return ""
	}
	return out.Email
}
