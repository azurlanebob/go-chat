package httpapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
	"github.com/azurlanebob/go-chat/internal/service"
	"github.com/gorilla/websocket"
)

func signTestAppJWT(t *testing.T, secret string, claims AppTokenClaims) string {
	t.Helper()
	headerBytes, err := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	payloadBytes, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	h := base64.RawURLEncoding.EncodeToString(headerBytes)
	p := base64.RawURLEncoding.EncodeToString(payloadBytes)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(h + "." + p))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return h + "." + p + "." + sig
}

func TestAppSessionVerifier_VerifyAndRevocation(t *testing.T) {
	const secret = "go-chat-bob57-test-secret-key-32-bytes"
	cache := repository.NewMemoryCacheAndBroker()
	verifier := NewAppSessionVerifier(secret, "tw_session", 30, cache)
	now := time.Now().Unix()

	validTok := signTestAppJWT(t, secret, AppTokenClaims{
		Iss:      AppTokenIssuer,
		Aud:      AppTokenAudience,
		Sub:      "user-sub-1",
		Email:    "owner@example.com",
		Name:     "Bob",
		JTI:      "jti-valid-1",
		Iat:      now,
		Exp:      now + 86400,
		AuthTime: now,
	})

	claims, err := verifier.Verify(context.Background(), validTok)
	if err != nil {
		t.Fatalf("expected valid token, got err: %v", err)
	}
	if claims.Sub != "user-sub-1" || claims.Email != "owner@example.com" {
		t.Fatalf("unexpected claims: %+v", claims)
	}

	// Revoke token -> must fail with ErrRevokedToken
	cache.RevokeToken(context.Background(), "jti-valid-1", time.Hour)
	if _, err := verifier.Verify(context.Background(), validTok); err != ErrRevokedToken {
		t.Fatalf("expected ErrRevokedToken, got %v", err)
	}

	// Forged token with wrong secret -> must fail
	forgedTok := signTestAppJWT(t, "wrong-secret", AppTokenClaims{
		Iss:      AppTokenIssuer,
		Aud:      AppTokenAudience,
		Sub:      "attacker",
		Email:    "owner@example.com",
		JTI:      "jti-forged",
		Iat:      now,
		Exp:      now + 86400,
		AuthTime: now,
	})
	if _, err := verifier.Verify(context.Background(), forgedTok); err != ErrInvalidToken {
		t.Fatalf("expected ErrInvalidToken for forged jwt, got %v", err)
	}

	// Expired token -> must fail
	expiredTok := signTestAppJWT(t, secret, AppTokenClaims{
		Iss:      AppTokenIssuer,
		Aud:      AppTokenAudience,
		Sub:      "user-sub-1",
		JTI:      "jti-expired",
		Iat:      now - 7200,
		Exp:      now - 60,
		AuthTime: now - 7200,
	})
	if _, err := verifier.Verify(context.Background(), expiredTok); err != ErrExpiredToken {
		t.Fatalf("expected ErrExpiredToken, got %v", err)
	}

	// Exceeded 30-day auth_time absolute cap -> must fail
	oldAuthTok := signTestAppJWT(t, secret, AppTokenClaims{
		Iss:      AppTokenIssuer,
		Aud:      AppTokenAudience,
		Sub:      "user-sub-1",
		JTI:      "jti-old-auth",
		Iat:      now,
		Exp:      now + 86400,
		AuthTime: now - (31 * 86400),
	})
	if _, err := verifier.Verify(context.Background(), oldAuthTok); err != ErrExpiredToken {
		t.Fatalf("expected ErrExpiredToken for exceeded auth_time cap, got %v", err)
	}
}

func TestHandler_WebSocketAndTravelEstimateAuthAndOwnership(t *testing.T) {
	const secret = "go-chat-ws-auth-test-secret-32-bytes"
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	repo := repository.NewMemoryMessageRepository()
	_ = repo.SaveCharacterVisibility(context.Background(), domain.PlayerCharacterContext{
		ID:      "char-alice-1",
		UserSub: "sub-alice",
		WorldID: domain.DefaultWorldID,
		Name:    "Alice",
	})
	cache := repository.NewMemoryCacheAndBroker()
	hotPath := service.NewHotPathService(repo, cache, logger)
	sceneDir := director.NewSceneDirector(repo, cache, cache, nil, 1, logger)
	h := NewHandler(hotPath, sceneDir, cache, logger)
	h.SetAuthVerifier(NewAppSessionVerifier(secret, "tw_session", 30, cache))

	srv := httptest.NewServer(h.Routes())
	defer srv.Close()

	now := time.Now().Unix()
	aliceTok := signTestAppJWT(t, secret, AppTokenClaims{
		Iss:      AppTokenIssuer,
		Aud:      AppTokenAudience,
		Sub:      "sub-alice",
		Email:    "alice@example.com",
		JTI:      "jti-alice-1",
		Iat:      now,
		Exp:      now + 86400,
		AuthTime: now,
	})
	bobTok := signTestAppJWT(t, secret, AppTokenClaims{
		Iss:      AppTokenIssuer,
		Aud:      AppTokenAudience,
		Sub:      "sub-bob",
		Email:    "bob@example.com",
		JTI:      "jti-bob-1",
		Iat:      now,
		Exp:      now + 86400,
		AuthTime: now,
	})

	wsBase := "ws" + strings.TrimPrefix(srv.URL, "http")

	// 1. Unauthenticated WS handshake -> 401
	_, resp, err := websocket.DefaultDialer.Dial(wsBase+"/ws/tavern-1?character_id=char-alice-1", nil)
	if err == nil {
		t.Fatalf("expected unauthenticated WS dial to fail")
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %v", resp)
	}

	// 2. Bob attempting to impersonate Alice's character -> 403
	bobHeaders := http.Header{
		"Cookie": []string{"tw_session=" + bobTok},
		"Origin": []string{"https://app-uat.azurlane.uk"},
	}
	_, resp, err = websocket.DefaultDialer.Dial(wsBase+"/ws/tavern-1?character_id=char-alice-1", bobHeaders)
	if err == nil {
		t.Fatalf("expected cross-account character WS dial to fail")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403, got %v", resp)
	}

	// 3. Alice with valid HttpOnly Cookie + allowed origin -> succeeds
	aliceHeaders := http.Header{
		"Cookie": []string{"tw_session=" + aliceTok},
		"Origin": []string{"https://app-uat.azurlane.uk"},
	}
	conn, resp, err := websocket.DefaultDialer.Dial(wsBase+"/ws/tavern-1?character_id=char-alice-1", aliceHeaders)
	if err != nil {
		t.Fatalf("expected Alice WS dial to succeed, got err=%v resp=%v", err, resp)
	}
	_ = conn.Close()

	// 4. Disallowed Origin -> rejected by CheckOrigin
	evilHeaders := http.Header{
		"Cookie": []string{"tw_session=" + aliceTok},
		"Origin": []string{"https://evil.example.com"},
	}
	_, resp, err = websocket.DefaultDialer.Dial(wsBase+"/ws/tavern-1?character_id=char-alice-1", evilHeaders)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected disallowed origin to be rejected with 403, got err=%v resp=%v", err, resp)
	}

	// 5. Travel estimate: unauthenticated -> 401, cross-owner -> 403, owner -> 200
	body := []byte(`{"room_id":"tavern-1","character_id":"char-alice-1","target_location":"港邊酒館"}`)
	req1, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/worlds/world_medieval/travel-estimate", bytes.NewReader(body))
	res1, err := http.DefaultClient.Do(req1)
	if err != nil || res1.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated travel-estimate, got err=%v status=%v", err, res1)
	}
	_ = res1.Body.Close()

	req2, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/worlds/world_medieval/travel-estimate", bytes.NewReader(body))
	req2.Header.Set("Authorization", "Bearer "+bobTok)
	res2, err := http.DefaultClient.Do(req2)
	if err != nil || res2.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-owner travel-estimate, got err=%v status=%v", err, res2)
	}
	_ = res2.Body.Close()

	req3, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/worlds/world_medieval/travel-estimate", bytes.NewReader(body))
	req3.Header.Set("Origin", "https://app-uat.azurlane.uk")
	req3.AddCookie(&http.Cookie{Name: "tw_session", Value: aliceTok})
	res3, err := http.DefaultClient.Do(req3)
	if err != nil || res3.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for owner travel-estimate, got err=%v status=%v", err, res3)
	}
	if res3.Header.Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("expected Access-Control-Allow-Credentials: true")
	}
	_ = res3.Body.Close()

	// 6. Revoke Alice's token -> WS immediately fails with 401
	cache.RevokeToken(context.Background(), "jti-alice-1", time.Hour)
	_, resp, err = websocket.DefaultDialer.Dial(wsBase+"/ws/tavern-1?character_id=char-alice-1", aliceHeaders)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after token revocation, got err=%v resp=%v", err, resp)
	}
}
