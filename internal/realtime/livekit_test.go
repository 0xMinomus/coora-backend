package realtime

import (
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestLiveKitMintRoomToken(t *testing.T) {
	unconfigured := NewLiveKitSigner("", "", "")
	if _, _, err := unconfigured.MintRoomToken("u1", "Art", "room-1", time.Hour); !errors.Is(err, ErrLiveKitNotConfigured) {
		t.Fatalf("expected ErrLiveKitNotConfigured, got %v", err)
	}

	signer := NewLiveKitSigner("wss://lk.example.com", "devkey", "secret-1234567890")
	tokStr, _, err := signer.MintRoomToken("user-1", "Art", WorkspaceRoomName("ws-42"), time.Hour)
	if err != nil {
		t.Fatalf("mint token failed: %v", err)
	}

	parsed, err := jwt.ParseWithClaims(tokStr, &LiveKitClaims{}, func(token *jwt.Token) (any, error) {
		return []byte("secret-1234567890"), nil
	})
	if err != nil || !parsed.Valid {
		t.Fatalf("failed to verify livekit jwt: %v", err)
	}
	claims := parsed.Claims.(*LiveKitClaims)
	if claims.Issuer != "devkey" || claims.Subject != "user-1" || claims.Name != "Art" {
		t.Fatalf("unexpected registered claims: %+v", claims.RegisteredClaims)
	}
	if !claims.Video.RoomJoin || claims.Video.Room != "coora-ws-ws-42" || !claims.Video.CanPublish || !claims.Video.CanSubscribe {
		t.Fatalf("unexpected video grant: %+v", claims.Video)
	}
}

func TestHubBroadcastIsolation(t *testing.T) {
	hub := NewHub()
	c1 := hub.Register("ws-a", "u1", nil)
	c2 := hub.Register("ws-b", "u2", nil)
	defer hub.Unregister(c1)
	defer hub.Unregister(c2)

	hub.Broadcast("ws-a", "task.created", "u1", map[string]string{"id": "t1"})

	select {
	case msg := <-c1.send:
		if len(msg) == 0 {
			t.Fatal("expected non-empty event payload")
		}
	default:
		t.Fatal("expected ws-a client to receive event")
	}

	select {
	case msg := <-c2.send:
		t.Fatalf("ws-b client must not receive ws-a event, got %s", string(msg))
	default:
	}
}
