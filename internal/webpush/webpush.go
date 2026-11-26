package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var (
	ErrSubscriptionGone        = errors.New("push subscription expired or unsubscribed")
	ErrInvalidEndpoint         = errors.New("push endpoint must be a public https URL")
	ErrInvalidSubscriptionKeys = errors.New("invalid Web Push p256dh or auth key")

	blockedPushPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"), // CGNAT / shared address space
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("169.254.0.0/16"), // link-local / cloud IMDS
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("224.0.0.0/4"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("::/128"),
		netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("100::/64"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("fc00::/7"),
		netip.MustParsePrefix("fe80::/10"),
		netip.MustParsePrefix("ff00::/8"),
	}
)

type Subscription struct {
	Endpoint   string
	P256DH     string
	AuthSecret string
}

type KeyPair struct {
	PublicKey  string
	PrivateKey string
}

type Client struct {
	keys               KeyPair
	ecKey              *ecdsa.PrivateKey
	subject            string
	http               *http.Client
	allowUnsafeForTest bool
}

// GenerateVAPIDKeys creates a fresh P-256 VAPID keypair encoded as base64url strings.
func GenerateVAPIDKeys() (KeyPair, error) {
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return KeyPair{}, err
	}
	return KeyPair{
		PublicKey:  base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()),
		PrivateKey: base64.RawURLEncoding.EncodeToString(priv.Bytes()),
	}, nil
}

// NewClient initializes a RFC 8291/8292 Web Push sender from base64url VAPID keys.
func NewClient(keys KeyPair, subject string) (*Client, error) {
	privBytes, err := decodeB64URL(keys.PrivateKey)
	if err != nil || len(privBytes) != 32 {
		return nil, errors.New("invalid VAPID private key")
	}
	pubBytes, err := decodeB64URL(keys.PublicKey)
	if err != nil || len(pubBytes) != 65 || pubBytes[0] != 0x04 {
		return nil, errors.New("invalid VAPID public key")
	}
	if _, err := ecdh.P256().NewPublicKey(pubBytes); err != nil {
		return nil, fmt.Errorf("invalid VAPID P-256 point: %w", err)
	}
	d := new(big.Int).SetBytes(privBytes)
	x := new(big.Int).SetBytes(pubBytes[1:33])
	y := new(big.Int).SetBytes(pubBytes[33:65])
	ecKey := &ecdsa.PrivateKey{
		PublicKey: ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y},
		D:         d,
	}
	subj := strings.TrimSpace(subject)
	if subj == "" {
		subj = "mailto:admin@coora.tech"
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		Proxy: nil, // Never route push requests through an ambient proxy that could reach internal targets.
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, ErrInvalidEndpoint
			}
			addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil || len(addrs) == 0 {
				return nil, fmt.Errorf("%w: failed to resolve host", ErrInvalidEndpoint)
			}
			var allowed []netip.Addr
			for _, ip := range addrs {
				unmapped := ip.Unmap()
				if !isPublicPushAddr(unmapped) {
					return nil, fmt.Errorf("%w: resolved to non-public address", ErrInvalidEndpoint)
				}
				allowed = append(allowed, unmapped)
			}
			var lastErr error
			for _, ip := range allowed {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}

	return &Client{
		keys: KeyPair{
			PublicKey:  base64.RawURLEncoding.EncodeToString(pubBytes),
			PrivateKey: base64.RawURLEncoding.EncodeToString(privBytes),
		},
		ecKey:   ecKey,
		subject: subj,
		http: &http.Client{
			Timeout:   8 * time.Second,
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// ValidateEndpoint checks that a Web Push subscription endpoint is a valid, public HTTPS URL (anti-SSRF).
func ValidateEndpoint(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 1024 {
		return ErrInvalidEndpoint
	}
	u, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return ErrInvalidEndpoint
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return ErrInvalidEndpoint
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !isPublicPushAddr(ip.Unmap()) {
			return ErrInvalidEndpoint
		}
		return nil
	}
	if !strings.Contains(host, ".") {
		return ErrInvalidEndpoint
	}
	return nil
}

// ValidateSubscriptionKeys verifies that p256dh and auth secrets are well-formed RFC 8291 browser keys.
func ValidateSubscriptionKeys(p256dhB64, authB64 string) error {
	uaPubBytes, err := decodeB64URL(p256dhB64)
	if err != nil {
		return ErrInvalidSubscriptionKeys
	}
	if _, err := ecdh.P256().NewPublicKey(uaPubBytes); err != nil {
		return ErrInvalidSubscriptionKeys
	}
	authSecret, err := decodeB64URL(authB64)
	if err != nil || len(authSecret) < 16 {
		return ErrInvalidSubscriptionKeys
	}
	return nil
}

func isPublicPushAddr(addr netip.Addr) bool {
	if !addr.IsValid() || addr.Zone() != "" {
		return false
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() || addr.IsInterfaceLocalMulticast() {
		return false
	}
	for _, p := range blockedPushPrefixes {
		if p.Contains(addr) {
			return false
		}
	}
	return addr.IsGlobalUnicast()
}

func (c *Client) PublicKey() string {
	return c.keys.PublicKey
}

// Send dispatches an encrypted Web Push message (RFC 8291 aes128gcm + RFC 8292 VAPID).
func (c *Client) Send(ctx context.Context, sub Subscription, payload []byte) error {
	rawEndpoint := strings.TrimSpace(sub.Endpoint)
	if !c.allowUnsafeForTest {
		if err := ValidateEndpoint(rawEndpoint); err != nil {
			return err
		}
	}
	endpointURL, err := url.Parse(rawEndpoint)
	if err != nil || endpointURL.Host == "" || (!c.allowUnsafeForTest && !strings.EqualFold(endpointURL.Scheme, "https")) {
		return ErrInvalidEndpoint
	}
	audience := strings.ToLower(endpointURL.Scheme) + "://" + endpointURL.Host

	body, err := EncryptPayload(sub.P256DH, sub.AuthSecret, payload)
	if err != nil {
		return err
	}
	jwtTok, err := c.signVAPIDJWT(audience, time.Now().UTC().Add(12*time.Hour))
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", fmt.Sprintf("vapid t=%s, k=%s", jwtTok, c.keys.PublicKey))
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", "86400")
	req.Header.Set("Urgency", "normal")

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return ErrSubscriptionGone
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("push endpoint HTTP %d", resp.StatusCode)
	}
	return nil
}

func (c *Client) signVAPIDJWT(audience string, exp time.Time) (string, error) {
	hdr, _ := json.Marshal(map[string]string{"typ": "JWT", "alg": "ES256"})
	claims, _ := json.Marshal(map[string]any{
		"aud": audience,
		"exp": exp.Unix(),
		"sub": c.subject,
	})
	signingInput := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signingInput))
	r, s, err := ecdsa.Sign(rand.Reader, c.ecKey, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// EncryptPayload encrypts payload bytes according to RFC 8291 (aes128gcm content encoding).
func EncryptPayload(p256dhB64, authB64 string, payload []byte) ([]byte, error) {
	uaPubBytes, err := decodeB64URL(p256dhB64)
	if err != nil {
		return nil, fmt.Errorf("invalid p256dh key: %w", err)
	}
	uaPub, err := ecdh.P256().NewPublicKey(uaPubBytes)
	if err != nil {
		return nil, fmt.Errorf("invalid p256dh point: %w", err)
	}
	authSecret, err := decodeB64URL(authB64)
	if err != nil || len(authSecret) < 16 {
		return nil, errors.New("invalid push auth secret")
	}

	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	asPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	asPubBytes := asPriv.PublicKey().Bytes()

	sharedSecret, err := asPriv.ECDH(uaPub)
	if err != nil {
		return nil, err
	}

	prkKey := hmacSHA256(authSecret, sharedSecret)
	keyInfo := make([]byte, 0, len("WebPush: info\x00")+len(uaPubBytes)+len(asPubBytes))
	keyInfo = append(keyInfo, "WebPush: info\x00"...)
	keyInfo = append(keyInfo, uaPubBytes...)
	keyInfo = append(keyInfo, asPubBytes...)
	ikm := hkdfExpandOne(prkKey, keyInfo, 32)

	prk := hmacSHA256(salt, ikm)
	cek := hkdfExpandOne(prk, []byte("Content-Encoding: aes128gcm\x00"), 16)
	nonce := hkdfExpandOne(prk, []byte("Content-Encoding: nonce\x00"), 12)

	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	record := make([]byte, len(payload)+1)
	copy(record, payload)
	record[len(payload)] = 0x02

	ciphertext := gcm.Seal(nil, nonce, record, nil)

	header := make([]byte, 16+4+1+len(asPubBytes))
	copy(header[:16], salt)
	binary.BigEndian.PutUint32(header[16:20], 4096)
	header[20] = byte(len(asPubBytes))
	copy(header[21:], asPubBytes)

	out := make([]byte, 0, len(header)+len(ciphertext))
	out = append(out, header...)
	out = append(out, ciphertext...)
	return out, nil
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}

func hkdfExpandOne(prk, info []byte, length int) []byte {
	mac := hmac.New(sha256.New, prk)
	mac.Write(info)
	mac.Write([]byte{0x01})
	return mac.Sum(nil)[:length]
}

func decodeB64URL(raw string) ([]byte, error) {
	cleaned := strings.TrimRight(strings.TrimSpace(raw), "=")
	if b, err := base64.RawURLEncoding.DecodeString(cleaned); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(cleaned)
}
