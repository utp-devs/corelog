package authtoken

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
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
	// jwksFetchTimeout bounds one fetch of the key set.
	jwksFetchTimeout = 5 * time.Second
	// jwksWaitBudget bounds how long a request waits for a fetch before it uses the key set it has.
	jwksWaitBudget = time.Second
)

// JWKSKeys resolves P-256 signing keys from a JWKS endpoint (RFC 7517). It caches the set for a TTL, refreshes
// once when a token names an unknown kid (rotation) with a rate limit, and keeps the last good set for at most an
// hour when the endpoint fails. The HTTP fetch never runs under the lock: one fetch is in flight at a time, and
// callers that need it wait for it at most waitBudget, then use the key set they already have. A slow endpoint
// therefore delays only the requests that need a new key, and only by that bound. It is safe for concurrent use.
type JWKSKeys struct {
	url          string
	client       *http.Client
	ttl          time.Duration
	minRefresh   time.Duration
	maxStale     time.Duration
	fetchTimeout time.Duration
	waitBudget   time.Duration
	now          func() time.Time

	mu          sync.Mutex
	keys        map[string]*ecdsa.PublicKey
	fetchedAt   time.Time
	attemptedAt time.Time
	inflight    *jwksFlight
}

// jwksFlight is one fetch shared by every caller that needs the key set while it runs.
type jwksFlight struct {
	done chan struct{}
}

var _ KeySource = (*JWKSKeys)(nil)

// NewJWKSKeys returns a key source for the key set at rawURL. The URL must be https, or http on a loopback
// address or on one of plainHTTPHosts (exact, case-insensitive host names, see ParsePlainHTTPHosts). Redirects are
// never followed. No request is sent until the first key is requested.
func NewJWKSKeys(rawURL string, plainHTTPHosts ...string) (*JWKSKeys, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return nil, errors.New("authtoken: JWKS URL must be an absolute URL")
	}
	if u.User != nil {
		return nil, errors.New("authtoken: JWKS URL must not carry user information")
	}
	host := strings.ToLower(u.Hostname())
	plainAllowed := isLoopbackHost(host) || containsHost(plainHTTPHosts, host)
	if u.Scheme != "https" && (u.Scheme != "http" || !plainAllowed) {
		return nil, errors.New("authtoken: JWKS URL must use https (http is allowed on loopback or on JWT_JWKS_HTTP_ALLOWED_HOSTS only)")
	}
	return &JWKSKeys{
		url: rawURL,
		client: &http.Client{
			Timeout:       jwksFetchTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		ttl:          jwksTTL,
		minRefresh:   jwksMinRefresh,
		maxStale:     jwksMaxStale,
		fetchTimeout: jwksFetchTimeout,
		waitBudget:   jwksWaitBudget,
		now:          time.Now,
	}, nil
}

// ParsePlainHTTPHosts reads the comma separated list of host names that may be reached over plain http. Entries are
// exact host names, compared case-insensitively. Wildcards, paths, ports, user information and address ranges are
// refused, so the list cannot widen by accident. An empty value means no host.
func ParsePlainHTTPHosts(csv string) ([]string, error) {
	if strings.TrimSpace(csv) == "" {
		return nil, nil
	}
	var hosts []string
	for _, raw := range strings.Split(csv, ",") {
		host := strings.ToLower(strings.TrimSpace(raw))
		if host == "" {
			return nil, errors.New("authtoken: JWT_JWKS_HTTP_ALLOWED_HOSTS has an empty entry")
		}
		if strings.ContainsAny(host, "*/:@?#[] \t") || strings.Contains(host, "..") {
			return nil, fmt.Errorf("authtoken: JWT_JWKS_HTTP_ALLOWED_HOSTS entry %q must be one exact host name", host)
		}
		if !containsHost(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	return hosts, nil
}

func containsHost(hosts []string, host string) bool {
	for _, h := range hosts {
		if strings.EqualFold(h, host) {
			return true
		}
	}
	return false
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
	now := j.now()
	j.mu.Lock()
	_, known := j.keys[kid]
	due := !known || now.Sub(j.fetchedAt) >= j.ttl
	j.mu.Unlock()
	if due {
		j.refresh(ctx, now)
	}

	j.mu.Lock()
	defer j.mu.Unlock()
	key, ok := j.keys[kid]
	if !ok || j.now().Sub(j.fetchedAt) > j.maxStale {
		return nil, ErrKeyNotFound
	}
	return key, nil
}

// refresh joins the fetch in flight, or starts one unless the last attempt is recent (rate limit). The caller then
// waits for the flight at most waitBudget or until ctx ends. The lock is not held while the endpoint is called.
func (j *JWKSKeys) refresh(ctx context.Context, now time.Time) {
	j.mu.Lock()
	fl := j.inflight
	if fl == nil {
		if !j.attemptedAt.IsZero() && now.Sub(j.attemptedAt) < j.minRefresh {
			j.mu.Unlock()
			return
		}
		j.attemptedAt = now
		fl = &jwksFlight{done: make(chan struct{})}
		j.inflight = fl
		go j.run(fl, now)
	}
	j.mu.Unlock()

	wait := time.NewTimer(j.waitBudget)
	defer wait.Stop()
	select {
	case <-fl.done:
	case <-ctx.Done():
	case <-wait.C:
	}
}

// run performs the fetch for a flight. A failed fetch keeps the previous key set. The fetch outlives the request
// that started it, so a caller that gives up does not cancel the refresh for the others.
func (j *JWKSKeys) run(fl *jwksFlight, startedAt time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), j.fetchTimeout)
	defer cancel()
	keys, err := j.fetch(ctx)

	j.mu.Lock()
	if err == nil {
		j.keys = keys
		j.fetchedAt = startedAt
	}
	j.inflight = nil
	j.mu.Unlock()
	close(fl.done)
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
	defer func() { _ = resp.Body.Close() }()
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
	// ParseUncompressedPublicKey checks that the point lies on the curve.
	return ecdsa.ParseUncompressedPublicKey(elliptic.P256(), point)
}
