package authtoken

import (
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// Defaults of JWKSKeys.
const (
	// jwksTTL is how long a fetched key set is used before the endpoint is asked again.
	jwksTTL = 5 * time.Minute
	// jwksMinRefresh bounds the fetch attempts, including the one triggered by an unknown kid.
	jwksMinRefresh = 30 * time.Second
	// jwksMaxStale is how long the last good key set keeps being used while the endpoint fails.
	jwksMaxStale = time.Hour
	// jwksMaxBytes bounds the size of the key set document.
	jwksMaxBytes = 64 << 10
)

// JWKSKeys resolves P-256 signing keys from a JWKS endpoint (RFC 7517). It caches the set for a TTL, refreshes
// once when a token names an unknown kid (rotation) with a rate limit, and keeps the last good set for at most an
// hour when the endpoint fails. It is safe for concurrent use; a refresh holds the lock, bounded by the HTTP timeout.
type JWKSKeys struct {
	url        string
	client     *http.Client
	ttl        time.Duration
	minRefresh time.Duration
	maxStale   time.Duration
	now        func() time.Time

	mu          sync.Mutex
	keys        map[string]*ecdsa.PublicKey
	fetchedAt   time.Time
	attemptedAt time.Time
}

var _ KeySource = (*JWKSKeys)(nil)

// NewJWKSKeys returns a key source for the key set at rawURL. The URL must be https, or http on a loopback
// address. No request is sent until the first key is requested.
func NewJWKSKeys(rawURL string) (*JWKSKeys, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return nil, errors.New("authtoken: JWKS URL must be an absolute URL")
	}
	if u.User != nil {
		return nil, errors.New("authtoken: JWKS URL must not carry user information")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname())) {
		return nil, errors.New("authtoken: JWKS URL must use https (http is allowed on loopback only)")
	}
	return &JWKSKeys{
		url: rawURL,
		client: &http.Client{
			Timeout:       5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		ttl:        jwksTTL,
		minRefresh: jwksMinRefresh,
		maxStale:   jwksMaxStale,
		now:        time.Now,
	}, nil
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Key implements KeySource.
func (j *JWKSKeys) Key(ctx context.Context, kid string) (*ecdsa.PublicKey, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	now := j.now()
	if _, known := j.keys[kid]; !known || now.Sub(j.fetchedAt) >= j.ttl {
		j.refreshLocked(ctx, now)
	}
	key, ok := j.keys[kid]
	if !ok || now.Sub(j.fetchedAt) > j.maxStale {
		return nil, ErrKeyNotFound
	}
	return key, nil
}

// refreshLocked fetches the key set unless an attempt happened less than minRefresh ago. A failed fetch keeps the
// previous set.
func (j *JWKSKeys) refreshLocked(ctx context.Context, now time.Time) {
	if !j.attemptedAt.IsZero() && now.Sub(j.attemptedAt) < j.minRefresh {
		return
	}
	j.attemptedAt = now
	keys, err := j.fetch(ctx)
	if err != nil {
		return
	}
	j.keys = keys
	j.fetchedAt = now
}

type jwksDocument struct {
	Keys []jwkEntry `json:"keys"`
}

type jwkEntry struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func (j *JWKSKeys) fetch(ctx context.Context) (map[string]*ecdsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, j.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := j.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("authtoken: JWKS endpoint answered %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, jwksMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > jwksMaxBytes {
		return nil, errors.New("authtoken: JWKS document too large")
	}
	var doc jwksDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	keys := map[string]*ecdsa.PublicKey{}
	for _, e := range doc.Keys {
		if e.Kid == "" || e.Kty != "EC" || e.Crv != "P-256" || (e.Use != "" && e.Use != "sig") {
			continue
		}
		key, err := ecKeyFromJWK(e)
		if err != nil {
			continue
		}
		keys[e.Kid] = key
	}
	if len(keys) == 0 {
		return nil, errors.New("authtoken: JWKS document has no usable ES256 key")
	}
	return keys, nil
}

// ecKeyFromJWK decodes a P-256 point and checks that it lies on the curve.
func ecKeyFromJWK(e jwkEntry) (*ecdsa.PublicKey, error) {
	x, err := base64.RawURLEncoding.DecodeString(e.X)
	if err != nil || len(x) != 32 {
		return nil, errors.New("authtoken: invalid x coordinate")
	}
	y, err := base64.RawURLEncoding.DecodeString(e.Y)
	if err != nil || len(y) != 32 {
		return nil, errors.New("authtoken: invalid y coordinate")
	}
	point := append(append([]byte{4}, x...), y...)
	if _, err := ecdh.P256().NewPublicKey(point); err != nil {
		return nil, err
	}
	return &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}, nil
}
