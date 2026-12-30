package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

const (
	AppTokenIssuer   = "taleweaving-auth"
	AppTokenAudience = "taleweaving-app"
)

var (
	ErrMissingToken = errors.New("missing authentication token")
	ErrInvalidToken = errors.New("invalid authentication token")
	ErrExpiredToken = errors.New("expired authentication token")
	ErrRevokedToken = errors.New("revoked authentication token")
)

// TokenRevocationChecker checks whether a JWT jti has been revoked in shared Redis DB 1 (`auth:revoked:{jti}`).
type TokenRevocationChecker interface {
	IsTokenRevoked(ctx context.Context, jti string) (bool, error)
}

type AppTokenClaims struct {
	Iss      string `json:"iss"`
	Aud      string `json:"aud"`
	Sub      string `json:"sub"`
	Email    string `json:"email"`
	Name     string `json:"name"`
	Picture  string `json:"picture"`
	JTI      string `json:"jti"`
	Iat      int64  `json:"iat"`
	Exp      int64  `json:"exp"`
	AuthTime int64  `json:"auth_time"`
}

type AppSessionVerifier struct {
	secret      []byte
	cookieName  string
	maxLifetime time.Duration
	revoker     TokenRevocationChecker
	nowFn       func() time.Time
}

func NewAppSessionVerifier(secret, cookieName string, maxLifetimeDays int, revoker TokenRevocationChecker) *AppSessionVerifier {
	cleanCookie := strings.TrimSpace(cookieName)
	if cleanCookie == "" {
		cleanCookie = "tw_session"
	}
	if maxLifetimeDays <= 0 {
		maxLifetimeDays = 30
	}
	return &AppSessionVerifier{
		secret:      []byte(strings.TrimSpace(secret)),
		cookieName:  cleanCookie,
		maxLifetime: time.Duration(maxLifetimeDays) * 24 * time.Hour,
		revoker:     revoker,
		nowFn:       time.Now,
	}
}

func (v *AppSessionVerifier) Configured() bool {
	return v != nil && len(v.secret) > 0
}

// ExtractToken reads the first-party JWT from Authorization: Bearer, HttpOnly Cookie (`tw_session`),
// or query parameter `token` (fallback for local dev WebSocket clients).
func (v *AppSessionVerifier) ExtractToken(r *http.Request) string {
	if r == nil {
		return ""
	}
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" {
		if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			if tok := strings.TrimSpace(auth[7:]); tok != "" {
				return tok
			}
		}
	}
	if cookie, err := r.Cookie(v.cookieName); err == nil && strings.TrimSpace(cookie.Value) != "" {
		return strings.TrimSpace(cookie.Value)
	}
	if qTok := strings.TrimSpace(r.URL.Query().Get("token")); qTok != "" {
		return qTok
	}
	return ""
}

func (v *AppSessionVerifier) AuthenticateRequest(r *http.Request) (*AppTokenClaims, error) {
	tok := v.ExtractToken(r)
	if tok == "" {
		return nil, ErrMissingToken
	}
	return v.Verify(r.Context(), tok)
}

func (v *AppSessionVerifier) Verify(ctx context.Context, rawToken string) (*AppTokenClaims, error) {
	if !v.Configured() {
		return nil, ErrInvalidToken
	}
	parts := strings.Split(strings.TrimSpace(rawToken), ".")
	if len(parts) != 3 {
		return nil, ErrInvalidToken
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, ErrInvalidToken
	}
	var header struct {
		Alg string `json:"alg"`
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil || header.Alg != "HS256" {
		return nil, ErrInvalidToken
	}

	providedSig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, ErrInvalidToken
	}
	mac := hmac.New(sha256.New, v.secret)
	_, _ = mac.Write([]byte(parts[0] + "." + parts[1]))
	expectedSig := mac.Sum(nil)
	if !hmac.Equal(expectedSig, providedSig) {
		return nil, ErrInvalidToken
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, ErrInvalidToken
	}
	var claims AppTokenClaims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil, ErrInvalidToken
	}

	if claims.Iss != AppTokenIssuer || claims.Aud != AppTokenAudience {
		return nil, ErrInvalidToken
	}
	claims.Sub = strings.TrimSpace(claims.Sub)
	claims.JTI = strings.TrimSpace(claims.JTI)
	claims.Email = strings.ToLower(strings.TrimSpace(claims.Email))
	if claims.Sub == "" || len(claims.Sub) > 128 || claims.JTI == "" {
		return nil, ErrInvalidToken
	}

	now := v.nowFn().Unix()
	if claims.Exp <= now {
		return nil, ErrExpiredToken
	}
	if claims.AuthTime > 0 && claims.AuthTime+int64(v.maxLifetime.Seconds()) <= now {
		return nil, ErrExpiredToken
	}

	if v.revoker != nil {
		revoked, rErr := v.revoker.IsTokenRevoked(ctx, claims.JTI)
		if rErr == nil && revoked {
			return nil, ErrRevokedToken
		}
	}

	return &claims, nil
}

var allowedOrigins = map[string]bool{
	"https://app-uat.azurlane.uk": true,
	"https://app.azurlane.uk":     true,
	"https://azurlane.uk":         true,
	"http://localhost:5173":       true,
	"http://127.0.0.1:5173":       true,
}

func IsAllowedOrigin(origin string) bool {
	return allowedOrigins[strings.TrimSpace(origin)]
}
