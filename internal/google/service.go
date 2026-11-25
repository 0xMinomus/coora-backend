package google

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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
	UserInfoURL  string // default https://openidconnect.googleapis.com/v1/userinfo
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
	if cfg.UserInfoURL == "" {
		cfg.UserInfoURL = "https://openidconnect.googleapis.com/v1/userinfo"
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

func hashOpaque(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

func (s *Service) BuildAuthURL(userID string) (string, error) {
	return s.BuildAuthURLWithBinding(context.Background(), userID, "")
}

// BuildAuthURLWithBinding builds a signed Google Drive OAuth URL optionally bound to a browser session cookie hash.
func (s *Service) BuildAuthURLWithBinding(ctx context.Context, userID, cookieHash string) (string, error) {
	if !s.Configured() {
		return "", ErrNotConfigured
	}
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	exp := time.Now().UTC().Add(10 * time.Minute).Unix()
	payload := fmt.Sprintf("%s|%d|%s|%s", userID, exp, base64.RawURLEncoding.EncodeToString(nonce), cookieHash)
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
	if email, provider, err := s.repo.GetUserLoginIdentity(ctx, userID); err == nil && provider == "google" && email != "" && !strings.HasSuffix(strings.ToLower(email), "@coora.invalid") {
		q.Set("login_hint", email)
	}
	return s.cfg.AuthBaseURL + "?" + q.Encode(), nil
}

func (s *Service) HandleCallback(ctx context.Context, code, state string) (string, error) {
	return s.HandleCallbackWithBinding(ctx, code, state, "")
}

// HandleCallbackWithBinding verifies HMAC state, single-use nonce, optional session cookie binding, and Google account ownership (BE-02).
func (s *Service) HandleCallbackWithBinding(ctx context.Context, code, state, cookieSecret string) (string, error) {
	if !s.Configured() {
		return "", ErrNotConfigured
	}
	payload, ok := verifyState(s.cfg.StateSecret, state)
	if !ok {
		return "", errors.New("invalid OAuth state signature")
	}
	parts := strings.Split(payload, "|")
	if len(parts) != 4 {
		return "", errors.New("malformed OAuth state payload")
	}
	userID := parts[0]
	expUnix, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().UTC().Unix() > expUnix {
		return "", errors.New("expired OAuth state")
	}
	if parts[3] != "" {
		if cookieSecret == "" || !hmac.Equal([]byte(parts[3]), []byte(hashOpaque(cookieSecret))) {
			return "", errors.New("OAuth browser session mismatch")
		}
	}
	fresh, err := s.repo.ConsumeOAuthStateNonce(ctx, hashOpaque("drive:"+parts[2]), time.Unix(expUnix, 0).UTC())
	if err != nil {
		return "", err
	}
	if !fresh {
		return "", errors.New("OAuth state already consumed")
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
	if ownerEmail, provider, idErr := s.repo.GetUserLoginIdentity(ctx, userID); idErr == nil && provider == "google" && ownerEmail != "" && !strings.HasSuffix(strings.ToLower(ownerEmail), "@coora.invalid") {
		if email == "" || !strings.EqualFold(strings.TrimSpace(email), strings.TrimSpace(ownerEmail)) {
			return "", ErrGoogleEmailMismatch
		}
	}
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

	token, err := s.validAccessToken(ctx, userID)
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

	// Note from FINDINGS.md §9.3: do NOT send sendNotificationEmail for type=anyone.
	// Kept type=anyone so embedded iframes load for teammates even when third-party Google cookies are absent.
	_, shareErr := s.googleJSON(ctx, token, http.MethodPost,
		s.cfg.APIBaseURL+"/drive/v3/files/"+url.PathEscape(created.ID)+"/permissions",
		map[string]any{"type": "anyone", "role": shareRole},
	)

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
		SharedAnyone: shareErr == nil,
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
	return s.repo.UpsertFileLink(ctx, FileLink{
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
}

func (s *Service) ListFiles(ctx context.Context, workspaceID string) ([]FileLink, error) {
	return s.repo.ListFileLinks(ctx, workspaceID)
}

func (s *Service) DeleteFileLink(ctx context.Context, workspaceID, linkID, actorUserID, actorRole string) error {
	link, err := s.repo.GetFileLink(ctx, workspaceID, linkID)
	if err != nil {
		return err
	}
	if actorRole != "owner" && link.OwnerUserID != actorUserID {
		return ErrForbidden
	}
	return s.repo.DeleteFileLink(ctx, workspaceID, linkID)
}

func (s *Service) validAccessToken(ctx context.Context, userID string) (string, error) {
	conn, err := s.repo.GetOAuthConnection(ctx, userID)
	if err != nil {
		return "", err
	}
	if conn.GrantedScope != "" && !strings.Contains(conn.GrantedScope, DriveFileScope) {
		return "", ErrInsufficientScope
	}
	if conn.AccessTokenEnc != "" && conn.TokenExpiry != nil && time.Now().UTC().Before(conn.TokenExpiry.Add(-60*time.Second)) {
		if access, err := decryptToken(s.cfg.TokenEncKey, conn.AccessTokenEnc); err == nil && access != "" {
			return access, nil
		}
	}
	refresh, err := decryptToken(s.cfg.TokenEncKey, conn.RefreshTokenEnc)
	if err != nil || refresh == "" {
		return "", ErrNotConnected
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
		return "", fmt.Errorf("refresh google token: %w", err)
	}
	accessEnc, err := encryptToken(s.cfg.TokenEncKey, out.AccessToken)
	if err != nil {
		return "", err
	}
	exp := time.Now().UTC().Add(time.Duration(out.ExpiresIn) * time.Second)
	conn.AccessTokenEnc = accessEnc
	conn.TokenExpiry = &exp
	_ = s.repo.UpsertOAuthConnection(ctx, conn)
	return out.AccessToken, nil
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.UserInfoURL, nil)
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
