package authtoken

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

func newP256Key(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// signES256 issues a token with the given kid and time claims relative to now.
func signES256(t *testing.T, key *ecdsa.PrivateKey, kid string, exp time.Time) string {
	t.Helper()
	claims := Claims{
		UserID: uuid.New(),
		Role:   "member",
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.NewString(),
			IssuedAt:  jwt.NewNumericDate(time.Now().Add(-time.Minute)),
			ExpiresAt: jwt.NewNumericDate(exp),
			Issuer:    "corelog-auth",
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	tok.Header["kid"] = kid
	raw, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func publicPEM(t *testing.T, key *ecdsa.PublicKey) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func staticVerifier(t *testing.T, key *ecdsa.PrivateKey) *AsymmetricVerifier {
	t.Helper()
	v, err := NewAsymmetricVerifier(StaticKeys{KeyID(&key.PublicKey): &key.PublicKey})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestVerifyES256(t *testing.T) {
	key := newP256Key(t)
	kid := KeyID(&key.PublicKey)
	v := staticVerifier(t, key)
	ctx := context.Background()

	t.Run("valid token", func(t *testing.T) {
		claims, err := v.Verify(ctx, signES256(t, key, kid, time.Now().Add(5*time.Minute)))
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		if claims.Role != "member" || claims.UserID == uuid.Nil {
			t.Fatalf("unexpected claims: %+v", claims)
		}
	})

	t.Run("expired beyond leeway", func(t *testing.T) {
		_, err := v.Verify(ctx, signES256(t, key, kid, time.Now().Add(-2*time.Minute)))
		if !errors.Is(err, ErrTokenExpired) {
			t.Fatalf("err = %v, want ErrTokenExpired", err)
		}
	})

	t.Run("expired within leeway is accepted", func(t *testing.T) {
		if _, err := v.Verify(ctx, signES256(t, key, kid, time.Now().Add(-10*time.Second))); err != nil {
			t.Fatalf("token inside the 30 s leeway rejected: %v", err)
		}
	})

	t.Run("wrong kid", func(t *testing.T) {
		_, err := v.Verify(ctx, signES256(t, key, "unknown", time.Now().Add(time.Minute)))
		if !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("err = %v, want ErrInvalidToken", err)
		}
	})

	t.Run("missing kid", func(t *testing.T) {
		claims := Claims{UserID: uuid.New(), RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute))}}
		tok := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
		raw, _ := tok.SignedString(key)
		if _, err := v.Verify(ctx, raw); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("err = %v, want ErrInvalidToken", err)
		}
	})

	t.Run("forged signature with expired claims reports invalid, not expired", func(t *testing.T) {
		other := newP256Key(t)
		raw := signES256(t, other, kid, time.Now().Add(-time.Hour))
		_, err := v.Verify(ctx, raw)
		if !errors.Is(err, ErrInvalidToken) || errors.Is(err, ErrTokenExpired) {
			t.Fatalf("err = %v, want ErrInvalidToken only", err)
		}
	})

	t.Run("missing exp", func(t *testing.T) {
		claims := Claims{UserID: uuid.New()}
		tok := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
		tok.Header["kid"] = kid
		raw, _ := tok.SignedString(key)
		if _, err := v.Verify(ctx, raw); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("err = %v, want ErrInvalidToken", err)
		}
	})

	t.Run("alg none is refused", func(t *testing.T) {
		claims := Claims{UserID: uuid.New(), RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute))}}
		tok := jwt.NewWithClaims(jwt.SigningMethodNone, claims)
		tok.Header["kid"] = kid
		raw, _ := tok.SignedString(jwt.UnsafeAllowNoneSignatureType)
		if _, err := v.Verify(ctx, raw); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("err = %v, want ErrInvalidToken", err)
		}
	})
}

// TestAlgorithmConfusion signs HS256 tokens with the public key material as the HMAC secret, the classic attack
// on verifiers that pick the algorithm from the token.
func TestAlgorithmConfusion(t *testing.T) {
	key := newP256Key(t)
	kid := KeyID(&key.PublicKey)
	pubPEM := publicPEM(t, &key.PublicKey)
	claims := Claims{UserID: uuid.New(), Role: "platform_admin", RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute))}}

	// The public key PEM is the attacker's guess of the HMAC secret. The configured HS256 secret is different.
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tok.Header["kid"] = kid
	raw, err := tok.SignedString([]byte(pubPEM))
	if err != nil {
		t.Fatal(err)
	}
	SetAsymmetricVerifier(staticVerifier(t, key))
	defer SetAsymmetricVerifier(nil)
	if _, err := Parse("configured-hs-secret-0123456789abcdef", raw); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("HS256 token signed with the public key accepted: err = %v", err)
	}
}

func TestParseRoutesByAlgorithm(t *testing.T) {
	const secret = "legacy-hs256-secret-0123456789abcdef"
	legacy, err := GenerateWithSession(secret, time.Hour, uuid.New(), "member", uuid.New())
	if err != nil {
		t.Fatal(err)
	}

	t.Run("HS256 keeps working without asymmetric keys", func(t *testing.T) {
		SetAsymmetricVerifier(nil)
		if _, err := Parse(secret, legacy); err != nil {
			t.Fatalf("legacy token rejected: %v", err)
		}
	})

	t.Run("HS256 keeps working next to asymmetric keys", func(t *testing.T) {
		key := newP256Key(t)
		SetAsymmetricVerifier(staticVerifier(t, key))
		defer SetAsymmetricVerifier(nil)
		if _, err := Parse(secret, legacy); err != nil {
			t.Fatalf("legacy token rejected: %v", err)
		}
	})

	t.Run("ES256 without a verifier is refused", func(t *testing.T) {
		SetAsymmetricVerifier(nil)
		key := newP256Key(t)
		raw := signES256(t, key, KeyID(&key.PublicKey), time.Now().Add(time.Minute))
		if _, err := Parse(secret, raw); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("err = %v, want ErrInvalidToken", err)
		}
	})

	t.Run("ES256 through Parse", func(t *testing.T) {
		key := newP256Key(t)
		SetAsymmetricVerifier(staticVerifier(t, key))
		defer SetAsymmetricVerifier(nil)
		raw := signES256(t, key, KeyID(&key.PublicKey), time.Now().Add(-time.Minute*3))
		if _, err := Parse(secret, raw); !errors.Is(err, ErrTokenExpired) {
			t.Fatalf("err = %v, want ErrTokenExpired", err)
		}
	})
}

func TestParsePublicKeysPEM(t *testing.T) {
	key := newP256Key(t)
	keys, err := ParsePublicKeysPEM(publicPEM(t, &key.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := keys[KeyID(&key.PublicKey)]; !ok {
		t.Fatal("key not indexed by its kid")
	}
	if _, err := ParsePublicKeysPEM("not pem"); err == nil {
		t.Fatal("empty PEM accepted")
	}
	rsaPEM := "-----BEGIN PUBLIC KEY-----\nMAA=\n-----END PUBLIC KEY-----\n"
	if _, err := ParsePublicKeysPEM(rsaPEM); err == nil {
		t.Fatal("malformed key accepted")
	}
}

// jwksServer serves a mutable key set, so the test can rotate keys.
type jwksServer struct {
	mu   sync.Mutex
	body []byte
	srv  *httptest.Server
}

func newJWKSServer(t *testing.T) *jwksServer {
	t.Helper()
	s := &jwksServer{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(s.body)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *jwksServer) publish(t *testing.T, kids map[string]*ecdsa.PublicKey) {
	t.Helper()
	doc := jwksDocument{}
	for kid, k := range kids {
		// The uncompressed point is 0x04 || X || Y with 32 bytes each: it replaces the deprecated PublicKey.X and .Y.
		ecdhKey, ecdhErr := k.ECDH()
		if ecdhErr != nil {
			t.Fatalf("ECDH: %v", ecdhErr)
		}
		point := ecdhKey.Bytes()
		doc.Keys = append(doc.Keys, jwkEntry{
			Kty: "EC", Crv: "P-256", Kid: kid, Use: "sig",
			X: base64.RawURLEncoding.EncodeToString(point[1:33]),
			Y: base64.RawURLEncoding.EncodeToString(point[33:65]),
		})
	}
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.body = body
	s.mu.Unlock()
}

func TestJWKSRotationAndStaleness(t *testing.T) {
	ctx := context.Background()
	keyA := newP256Key(t)
	keyB := newP256Key(t)
	kidA, kidB := "kid-a", "kid-b"

	srv := newJWKSServer(t)
	srv.publish(t, map[string]*ecdsa.PublicKey{kidA: &keyA.PublicKey})

	jwks, err := NewJWKSKeys(srv.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Now()
	jwks.now = func() time.Time { return clock }
	jwks.minRefresh = 0
	v, err := NewAsymmetricVerifier(jwks)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := v.Verify(ctx, signES256(t, keyA, kidA, clock.Add(time.Minute))); err != nil {
		t.Fatalf("token with the published key rejected: %v", err)
	}

	// Rotation: the endpoint now publishes only kid-b. A token with kid-b triggers a refresh.
	srv.publish(t, map[string]*ecdsa.PublicKey{kidB: &keyB.PublicKey})
	if _, err := v.Verify(ctx, signES256(t, keyB, kidB, clock.Add(time.Minute))); err != nil {
		t.Fatalf("token with the rotated key rejected: %v", err)
	}
	if _, err := v.Verify(ctx, signES256(t, keyA, kidA, clock.Add(time.Minute))); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("retired key still accepted: %v", err)
	}

	// Stale tolerance: the endpoint goes away. The last good set is used for one hour, then refused.
	srv.srv.Close()
	clock = clock.Add(30 * time.Minute)
	if _, err := v.Verify(ctx, signES256(t, keyB, kidB, clock.Add(time.Minute))); err != nil {
		t.Fatalf("stale key set not tolerated within 1 h: %v", err)
	}
	clock = clock.Add(31 * time.Minute)
	if _, err := v.Verify(ctx, signES256(t, keyB, kidB, clock.Add(time.Minute))); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("key set used beyond 1 h: %v", err)
	}
}

func TestJWKSRefreshIsRateLimited(t *testing.T) {
	srv := newJWKSServer(t)
	srv.publish(t, map[string]*ecdsa.PublicKey{})
	hits := 0
	wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		srv.srv.Config.Handler.ServeHTTP(w, r)
	}))
	defer wrapped.Close()

	jwks, err := NewJWKSKeys(wrapped.URL)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Now()
	jwks.now = func() time.Time { return clock }
	for i := 0; i < 5; i++ {
		if _, err := jwks.Key(context.Background(), "unknown"); !errors.Is(err, ErrKeyNotFound) {
			t.Fatalf("err = %v, want ErrKeyNotFound", err)
		}
	}
	if hits != 1 {
		t.Fatalf("endpoint hit %d times for unknown kids within the rate limit, want 1", hits)
	}
}

func TestNewJWKSKeysRejectsInsecureURL(t *testing.T) {
	for _, raw := range []string{"http://auth.example.com/jwks", "https://user:pw@auth.example.com/jwks", "relative/path"} {
		if _, err := NewJWKSKeys(raw); err == nil {
			t.Fatalf("%q accepted", raw)
		}
	}
	if _, err := NewJWKSKeys("http://127.0.0.1:9000/.well-known/jwks.json"); err != nil {
		t.Fatalf("loopback http rejected: %v", err)
	}
}

// jwksBodyFor encodes a key set document for the given kids.
func jwksBodyFor(t *testing.T, kids map[string]*ecdsa.PublicKey) []byte {
	t.Helper()
	doc := jwksDocument{}
	for kid, k := range kids {
		// The uncompressed point is 0x04 || X || Y with 32 bytes each: it replaces the deprecated PublicKey.X and .Y.
		ecdhKey, ecdhErr := k.ECDH()
		if ecdhErr != nil {
			t.Fatalf("ECDH: %v", ecdhErr)
		}
		point := ecdhKey.Bytes()
		doc.Keys = append(doc.Keys, jwkEntry{
			Kty: "EC", Crv: "P-256", Kid: kid, Use: "sig",
			X: base64.RawURLEncoding.EncodeToString(point[1:33]),
			Y: base64.RawURLEncoding.EncodeToString(point[33:65]),
		})
	}
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// TestJWKSSlowEndpointIsBoundedAndSingleFlight holds the endpoint open: concurrent unknown-kid requests share one
// fetch and return within the wait budget instead of queueing behind it.
func TestJWKSSlowEndpointIsBoundedAndSingleFlight(t *testing.T) {
	keyA := newP256Key(t)
	body := jwksBodyFor(t, map[string]*ecdsa.PublicKey{"kid-a": &keyA.PublicKey})
	release := make(chan struct{})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		<-release
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	defer close(release)

	jwks, err := NewJWKSKeys(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	jwks.waitBudget = 100 * time.Millisecond

	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := jwks.Key(context.Background(), "kid-a"); !errors.Is(err, ErrKeyNotFound) {
				t.Errorf("err = %v, want ErrKeyNotFound while the fetch is pending", err)
			}
		}()
	}
	wg.Wait()
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("callers blocked for %v behind a slow endpoint", elapsed)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("endpoint hit %d times, want one shared fetch", got)
	}
}

// TestJWKSKnownKeyNotBlockedByRefresh: while a stale set is being refreshed from a slow endpoint, a known kid is
// answered from the previous set within the wait budget.
func TestJWKSKnownKeyNotBlockedByRefresh(t *testing.T) {
	keyA := newP256Key(t)
	body := jwksBodyFor(t, map[string]*ecdsa.PublicKey{"kid-a": &keyA.PublicKey})
	release := make(chan struct{})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) > 1 {
			<-release
		}
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	defer close(release)

	jwks, err := NewJWKSKeys(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	jwks.waitBudget = 100 * time.Millisecond
	if _, err := jwks.Key(context.Background(), "kid-a"); err != nil {
		t.Fatalf("initial fetch: %v", err)
	}

	// Ten minutes later the set is due for a refresh, which now blocks on the endpoint.
	jwks.now = func() time.Time { return time.Now().Add(10 * time.Minute) }
	start := time.Now()
	if _, err := jwks.Key(context.Background(), "kid-a"); err != nil {
		t.Fatalf("known key refused while refreshing: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("known key blocked for %v", elapsed)
	}
}
