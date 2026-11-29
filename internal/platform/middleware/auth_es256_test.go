package middleware

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/jhonsferg/corelog/internal/platform/authtoken"
)

// TestAuthenticateES256ThroughJWKS runs the middleware with an ES256 verifier fed by a JWKS endpoint, next to the
// legacy HS256 path.
func TestAuthenticateES256ThroughJWKS(t *testing.T) {
	const secret = "test-secret-at-least-32-chars-long"
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const kid = "auth-2026-11"
	jwksBody := fmt.Sprintf(`{"keys":[{"kty":"EC","crv":"P-256","kid":%q,"use":"sig","x":%q,"y":%q}]}`,
		kid, b64(key.X), b64(key.Y))
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(jwksBody))
	}))
	defer jwks.Close()

	keys, err := authtoken.NewJWKSKeys(jwks.URL)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := authtoken.NewAsymmetricVerifier(keys)
	if err != nil {
		t.Fatal(err)
	}
	authtoken.SetAsymmetricVerifier(verifier)
	t.Cleanup(func() { authtoken.SetAsymmetricVerifier(nil) })

	userID := uuid.New()
	handler := Authenticate(secret)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid, ok := UserIDFromContext(r.Context())
		if !ok || uid != userID {
			http.Error(w, "wrong user", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))

	signES256 := func(k *ecdsa.PrivateKey, kid string, exp time.Time) string {
		claims := authtoken.Claims{UserID: userID, Role: "member", RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(exp), IssuedAt: jwt.NewNumericDate(time.Now()),
		}}
		tok := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
		tok.Header["kid"] = kid
		raw, err := tok.SignedString(k)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}

	cases := []struct {
		name     string
		token    string
		wantCode int
		wantErr  string
	}{
		{"valid ES256", signES256(key, kid, time.Now().Add(5*time.Minute)), http.StatusOK, ""},
		{"expired ES256 reports the refresh code", signES256(key, kid, time.Now().Add(-5*time.Minute)), http.StatusUnauthorized, "auth.token_expired"},
		{"forged ES256 has no code", signES256(mustKey(t), kid, time.Now().Add(5*time.Minute)), http.StatusUnauthorized, ""},
		{"unknown kid has no code", signES256(key, "other", time.Now().Add(5*time.Minute)), http.StatusUnauthorized, ""},
		{"legacy HS256 still accepted", mustHS256(t, secret, userID), http.StatusOK, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer "+tc.token)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tc.wantCode, rec.Body.String())
			}
			var body struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if rec.Code == http.StatusUnauthorized {
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if body.Error.Code != tc.wantErr {
					t.Fatalf("code = %q, want %q", body.Error.Code, tc.wantErr)
				}
			}
		})
	}
}

func b64(n *big.Int) string {
	b := n.Bytes()
	out := make([]byte, 32)
	copy(out[32-len(b):], b)
	return base64.RawURLEncoding.EncodeToString(out)
}

func mustKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func mustHS256(t *testing.T, secret string, userID uuid.UUID) string {
	t.Helper()
	raw, err := authtoken.Generate(secret, time.Hour, userID, "member")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
