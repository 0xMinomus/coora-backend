package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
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

type GoogleConfig struct {
	ClientID        string
	ClientSecret    string
	RedirectURL     string
	StateSecret     []byte
	SuccessRedirect string
	AllowedOrigins  []string
	AuthBaseURL     string
	TokenURL        string
	TokenInfoURL    string
	UserInfoURL     string
}

type GoogleIdentity struct {
	Sub           string
	Email         string
	EmailVerified bool
	Name          string
	Picture       string
}

func (c *GoogleConfig) normalize() {
	if c.AuthBaseURL == "" {
		c.AuthBaseURL = "https://accounts.google.com/o/oauth2/v2/auth"
	}
	if c.TokenURL == "" {
		c.TokenURL = "https://oauth2.googleapis.com/token"
	}
	if c.TokenInfoURL == "" {
		c.TokenInfoURL = "https://oauth2.googleapis.com/tokeninfo"
	}
	if c.UserInfoURL == "" {
		c.UserInfoURL = "https://openidconnect.googleapis.com/v1/userinfo"
	}
}

func (c GoogleConfig) Configured() bool {
	return c.ClientID != "" && c.ClientSecret != ""
}

// IsGoogleLoginState checks whether an OAuth state parameter belongs to the login flow.
func IsGoogleLoginState(secret []byte, state string) bool {
	payload, ok := verifyLoginState(secret, state)
	return ok && strings.HasPrefix(payload, "login|")
}

// BuildGoogleLoginURLWithBinding builds a signed Google Sign-In URL bound to a browser session cookie hash and optional PKCE challenge (BE-05).
func (s *Service) BuildGoogleLoginURLWithBinding(requestedRedirect, cookieHash, codeChallenge string) (string, error) {
	if !s.googleCfg.Configured() {
		return "", ErrGoogleUnconfigured
	}
	if strings.TrimSpace(cookieHash) == "" {
		return "", errors.New("oauth browser cookie binding is required")
	}
	cleanChallenge := strings.TrimSpace(codeChallenge)
	if cleanChallenge != "" {
		if len(cleanChallenge) < 43 || len(cleanChallenge) > 128 || strings.Contains(cleanChallenge, "|") {
			return "", fmt.Errorf("%w: invalid PKCE code_challenge", ErrValidation)
		}
	}
	redirectTo := s.sanitizeRedirectTarget(requestedRedirect)
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	exp := time.Now().UTC().Add(10 * time.Minute).Unix()
	payload := fmt.Sprintf("login|%d|%s|%s|%s|%s", exp, base64.RawURLEncoding.EncodeToString(nonce), cookieHash, cleanChallenge, redirectTo)
	state := signLoginState(s.googleCfg.StateSecret, payload)

	q := url.Values{
		"client_id":     {s.googleCfg.ClientID},
		"redirect_uri":  {s.googleCfg.RedirectURL},
		"response_type": {"code"},
		"scope":         {"openid email profile"},
		"prompt":        {"select_account"},
		"state":         {state},
	}
	return s.googleCfg.AuthBaseURL + "?" + q.Encode(), nil
}

// HandleGoogleLoginCallbackWithBinding validates state signature, mandatory cookie binding, single-use nonce, and issues a one-time login code.
func (s *Service) HandleGoogleLoginCallbackWithBinding(ctx context.Context, code, state, cookieSecret string) (plainCode string, redirectTo string, err error) {
	if !s.googleCfg.Configured() {
		return "", "", ErrGoogleUnconfigured
	}
	payload, ok := verifyLoginState(s.googleCfg.StateSecret, state)
	if !ok {
		return "", "", errors.New("invalid OAuth state signature")
	}
	parts := strings.SplitN(payload, "|", 6)
	if len(parts) != 6 || parts[0] != "login" {
		return "", "", errors.New("malformed OAuth login state")
	}
	expUnix, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().UTC().Unix() > expUnix {
		return "", "", errors.New("expired OAuth state")
	}
	if parts[3] == "" || cookieSecret == "" || !hmac.Equal([]byte(parts[3]), []byte(HashToken(cookieSecret))) {
		return "", "", errors.New("OAuth browser session mismatch")
	}
	fresh, err := s.repo.ConsumeOAuthStateNonce(ctx, HashToken("login:"+parts[2]), time.Unix(expUnix, 0).UTC())
	if err != nil {
		return "", "", err
	}
	if !fresh {
		return "", "", errors.New("OAuth state already consumed")
	}
	codeChallenge := parts[4]
	redirectTo = s.sanitizeRedirectTarget(parts[5])

	var tokenResp struct {
		AccessToken string `json:"access_token"`
		IDToken     string `json:"id_token"`
	}
	if err := s.postGoogleForm(ctx, s.googleCfg.TokenURL, url.Values{
		"code":          {code},
		"client_id":     {s.googleCfg.ClientID},
		"client_secret": {s.googleCfg.ClientSecret},
		"redirect_uri":  {s.googleCfg.RedirectURL},
		"grant_type":    {"authorization_code"},
	}, &tokenResp); err != nil {
		return "", "", err
	}

	var ident GoogleIdentity
	if tokenResp.IDToken != "" {
		ident, err = s.VerifyGoogleIDToken(ctx, tokenResp.IDToken)
		if err != nil {
			return "", "", err
		}
	} else {
		ident, err = s.fetchGoogleUserInfo(ctx, tokenResp.AccessToken)
		if err != nil {
			return "", "", err
		}
	}

	u, err := s.repo.UpsertGoogleUser(ctx, ident.Sub, ident.Email, ident.Name, ident.Picture)
	if err != nil {
		return "", "", err
	}

	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	plainCode = base64.RawURLEncoding.EncodeToString(buf)
	if err := s.repo.SaveGoogleLoginCode(ctx, u.ID, HashToken(plainCode), codeChallenge, time.Now().UTC().Add(5*time.Minute)); err != nil {
		return "", "", err
	}
	return plainCode, redirectTo, nil
}

func (s *Service) ExchangeGoogleLoginCode(ctx context.Context, plainCode, codeVerifier string) (AuthResult, error) {
	if strings.TrimSpace(plainCode) == "" {
		return AuthResult{}, ErrInvalidToken
	}
	u, storedChallenge, err := s.repo.ConsumeGoogleLoginCode(ctx, HashToken(strings.TrimSpace(plainCode)))
	if err != nil {
		return AuthResult{}, err
	}
	if storedChallenge != "" {
		v := strings.TrimSpace(codeVerifier)
		if v == "" {
			return AuthResult{}, ErrInvalidToken
		}
		sum := sha256.Sum256([]byte(v))
		computed := base64.RawURLEncoding.EncodeToString(sum[:])
		if !hmac.Equal([]byte(storedChallenge), []byte(computed)) {
			return AuthResult{}, ErrInvalidToken
		}
	}
	return s.issueSession(ctx, u)
}

func (s *Service) LoginWithGoogleIDToken(ctx context.Context, idToken string) (AuthResult, error) {
	if s.googleCfg.ClientID == "" {
		return AuthResult{}, ErrGoogleUnconfigured
	}
	ident, err := s.VerifyGoogleIDToken(ctx, strings.TrimSpace(idToken))
	if err != nil {
		return AuthResult{}, err
	}
	u, err := s.repo.UpsertGoogleUser(ctx, ident.Sub, ident.Email, ident.Name, ident.Picture)
	if err != nil {
		return AuthResult{}, err
	}
	return s.issueSession(ctx, u)
}

func (s *Service) VerifyGoogleIDToken(ctx context.Context, idToken string) (GoogleIdentity, error) {
	if idToken == "" {
		return GoogleIdentity{}, ErrInvalidGoogleToken
	}
	endpoint := s.googleCfg.TokenInfoURL + "?id_token=" + url.QueryEscape(idToken)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return GoogleIdentity{}, err
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return GoogleIdentity{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return GoogleIdentity{}, ErrInvalidGoogleToken
	}

	var raw struct {
		Iss           string `json:"iss"`
		Sub           string `json:"sub"`
		Aud           string `json:"aud"`
		Email         string `json:"email"`
		EmailVerified any    `json:"email_verified"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return GoogleIdentity{}, ErrInvalidGoogleToken
	}
	if raw.Iss != "https://accounts.google.com" && raw.Iss != "accounts.google.com" {
		return GoogleIdentity{}, ErrInvalidGoogleToken
	}
	if raw.Sub == "" || raw.Email == "" {
		return GoogleIdentity{}, ErrInvalidGoogleToken
	}
	if s.googleCfg.ClientID != "" && raw.Aud != s.googleCfg.ClientID {
		return GoogleIdentity{}, ErrInvalidGoogleToken
	}
	verified := false
	switch v := raw.EmailVerified.(type) {
	case bool:
		verified = v
	case string:
		verified = strings.EqualFold(v, "true")
	}
	if !verified {
		return GoogleIdentity{}, ErrInvalidGoogleToken
	}
	return GoogleIdentity{
		Sub:           raw.Sub,
		Email:         raw.Email,
		EmailVerified: true,
		Name:          raw.Name,
		Picture:       raw.Picture,
	}, nil
}

func (s *Service) fetchGoogleUserInfo(ctx context.Context, accessToken string) (GoogleIdentity, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.googleCfg.UserInfoURL, nil)
	if err != nil {
		return GoogleIdentity{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return GoogleIdentity{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return GoogleIdentity{}, ErrInvalidGoogleToken
	}
	var out struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return GoogleIdentity{}, ErrInvalidGoogleToken
	}
	if out.Sub == "" || out.Email == "" || !out.EmailVerified {
		return GoogleIdentity{}, ErrInvalidGoogleToken
	}
	return GoogleIdentity{
		Sub:           out.Sub,
		Email:         out.Email,
		EmailVerified: true,
		Name:          out.Name,
		Picture:       out.Picture,
	}, nil
}

func (s *Service) postGoogleForm(ctx context.Context, endpoint string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.httpClient.Do(req)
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

func (s *Service) sanitizeRedirectTarget(requested string) string {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		return s.googleCfg.SuccessRedirect
	}
	u, err := url.Parse(requested)
	if err != nil || !u.IsAbs() {
		return s.googleCfg.SuccessRedirect
	}
	origin := u.Scheme + "://" + u.Host
	for _, allowed := range s.googleCfg.AllowedOrigins {
		if strings.EqualFold(strings.TrimSpace(allowed), origin) || strings.TrimSpace(allowed) == "*" {
			return requested
		}
	}
	if defU, err := url.Parse(s.googleCfg.SuccessRedirect); err == nil && defU.IsAbs() {
		if strings.EqualFold(defU.Scheme+"://"+defU.Host, origin) {
			return requested
		}
	}
	return s.googleCfg.SuccessRedirect
}

func signLoginState(secret []byte, payload string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(payload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + sig
}

func verifyLoginState(secret []byte, state string) (string, bool) {
	encPayload, sig, ok := strings.Cut(state, ".")
	if !ok || encPayload == "" || sig == "" {
		return "", false
	}
	rawPayload, err := base64.RawURLEncoding.DecodeString(encPayload)
	if err != nil {
		return "", false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(rawPayload)
	expected := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(expected)) {
		return "", false
	}
	return string(rawPayload), true
}
