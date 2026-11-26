package webpush

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebPushEncryptDecryptAndVAPIDSend(t *testing.T) {
	keys, err := GenerateVAPIDKeys()
	if err != nil {
		t.Fatalf("GenerateVAPIDKeys: %v", err)
	}
	client, err := NewClient(keys, "mailto:test@coora.tech")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	uaPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ua key: %v", err)
	}
	authSecret := make([]byte, 16)
	_, _ = rand.Read(authSecret)

	var gotAuth, gotCE string
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotCE = r.Header.Get("Content-Encoding")
		gotBody = make([]byte, r.ContentLength)
		_, _ = r.Body.Read(gotBody)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	sub := Subscription{
		Endpoint:   srv.URL + "/push/sub-1",
		P256DH:     base64.RawURLEncoding.EncodeToString(uaPriv.PublicKey().Bytes()),
		AuthSecret: base64.RawURLEncoding.EncodeToString(authSecret),
	}
	wantPayload := []byte(`{"title":"New Task","body":"Review PR"}`)
	if err := client.Send(t.Context(), sub, wantPayload); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if !strings.HasPrefix(gotAuth, "vapid t=") || gotCE != "aes128gcm" {
		t.Fatalf("unexpected headers auth=%q ce=%q", gotAuth, gotCE)
	}

	// Verify VAPID JWT ES256 signature.
	tokenPart := strings.TrimPrefix(strings.Split(gotAuth, ",")[0], "vapid t=")
	jwtParts := strings.Split(tokenPart, ".")
	if len(jwtParts) != 3 {
		t.Fatalf("expected 3 JWT segments, got %d", len(jwtParts))
	}
	sigBytes, _ := base64.RawURLEncoding.DecodeString(jwtParts[2])
	digest := sha256.Sum256([]byte(jwtParts[0] + "." + jwtParts[1]))
	if !ecdsa.Verify(&client.ecKey.PublicKey, digest[:], new(big.Int).SetBytes(sigBytes[:32]), new(big.Int).SetBytes(sigBytes[32:])) {
		t.Fatal("VAPID ES256 signature failed verification")
	}

	// Decrypt RFC 8291 aes128gcm ciphertext as the browser would.
	salt := gotBody[:16]
	idLen := int(gotBody[20])
	if idLen != 65 || binary.BigEndian.Uint32(gotBody[16:20]) != 4096 {
		t.Fatalf("unexpected aes128gcm header")
	}
	asPubBytes := gotBody[21 : 21+idLen]
	ciphertext := gotBody[21+idLen:]

	asPub, _ := ecdh.P256().NewPublicKey(asPubBytes)
	shared, _ := uaPriv.ECDH(asPub)
	prkKey := hmacSHA256(authSecret, shared)
	info := append([]byte("WebPush: info\x00"), uaPriv.PublicKey().Bytes()...)
	info = append(info, asPubBytes...)
	ikm := hkdfExpandOne(prkKey, info, 32)
	prk := hmacSHA256(salt, ikm)
	cek := hkdfExpandOne(prk, []byte("Content-Encoding: aes128gcm\x00"), 16)
	nonce := hkdfExpandOne(prk, []byte("Content-Encoding: nonce\x00"), 12)

	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		t.Fatalf("decrypt aes128gcm failed: %v", err)
	}
	if string(plain) != string(wantPayload)+"\x02" {
		t.Fatalf("decrypted payload mismatch: got %q", string(plain))
	}

	// 410 Gone maps to ErrSubscriptionGone.
	goneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
	}))
	defer goneSrv.Close()
	sub.Endpoint = goneSrv.URL
	if err := client.Send(t.Context(), sub, wantPayload); err != ErrSubscriptionGone {
		t.Fatalf("expected ErrSubscriptionGone, got %v", err)
	}
}
