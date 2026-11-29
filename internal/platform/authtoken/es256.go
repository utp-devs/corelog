package authtoken

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// AlgES256 is the only asymmetric signature algorithm accepted for access tokens.
const AlgES256 = "ES256"

// DefaultLeeway is the clock skew tolerated when checking the exp claim of an asymmetric token.
const DefaultLeeway = 30 * time.Second

// ErrTokenExpired reports a validly signed asymmetric token whose exp claim lies in the past (beyond the leeway).
// The middleware turns it into the code auth.token_expired so that clients know a refresh can help.
var ErrTokenExpired = errors.New("authtoken: token expired")

// ErrKeyNotFound reports that no usable public key matches the kid of a token.
var ErrKeyNotFound = errors.New("authtoken: no usable key for the token key identifier")

// KeySource resolves the public key of an asymmetric token from its kid header.
type KeySource interface {
	Key(ctx context.Context, kid string) (*ecdsa.PublicKey, error)
}

// StaticKeys is a KeySource backed by a fixed set of P-256 public keys, indexed by kid.
type StaticKeys map[string]*ecdsa.PublicKey

// Key implements KeySource.
func (s StaticKeys) Key(_ context.Context, kid string) (*ecdsa.PublicKey, error) {
	k, ok := s[kid]
	if !ok {
		return nil, ErrKeyNotFound
	}
	return k, nil
}

// AsymmetricVerifier checks ES256 access tokens: the signature against the key named by the kid header, the
// algorithm pinned to ES256 (never none, never an HMAC algorithm), exp required and checked with leeway.
// It is safe for concurrent use.
type AsymmetricVerifier struct {
	keys   KeySource
	leeway time.Duration
}

// NewAsymmetricVerifier builds a verifier that resolves keys through keys, with the default leeway.
func NewAsymmetricVerifier(keys KeySource) (*AsymmetricVerifier, error) {
	if keys == nil {
		return nil, errors.New("authtoken: a key source is required")
	}
	return &AsymmetricVerifier{keys: keys, leeway: DefaultLeeway}, nil
}

// Verify returns the claims of a valid ES256 token. A token that is signed correctly but expired is reported as
// ErrTokenExpired; every other failure is ErrInvalidToken.
func (v *AsymmetricVerifier) Verify(ctx context.Context, raw string) (*Claims, error) {
	claims := &Claims{}
	keyMatched := false
	token, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		kid, ok := t.Header["kid"].(string)
		if !ok || kid == "" {
			return nil, ErrInvalidToken
		}
		key, err := v.keys.Key(ctx, kid)
		if err != nil {
			return nil, ErrInvalidToken
		}
		keyMatched = true
		return key, nil
	},
		jwt.WithValidMethods([]string{AlgES256}),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(v.leeway),
	)
	if err != nil {
		// The parser validates the claims before the signature, so an expired token with a forged signature
		// carries both errors. Only a token whose key matched and whose signature verified may report expiry.
		if keyMatched && errors.Is(err, jwt.ErrTokenExpired) && !errors.Is(err, jwt.ErrTokenSignatureInvalid) {
			return nil, ErrTokenExpired
		}
		return nil, ErrInvalidToken
	}
	if !token.Valid || claims.UserID.String() == "" {
		return nil, ErrInvalidToken
	}
	return claims, nil
}

// ParsePublicKeysPEM reads a concatenation of PEM "PUBLIC KEY" blocks holding P-256 keys. Each key is indexed by
// its kid, which is the hexadecimal SHA-256 digest of its PKIX DER encoding (see KeyID).
func ParsePublicKeysPEM(data string) (StaticKeys, error) {
	keys := StaticKeys{}
	rest := []byte(data)
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "PUBLIC KEY" {
			return nil, fmt.Errorf("authtoken: unsupported PEM block %q", block.Type)
		}
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("authtoken: parse public key: %w", err)
		}
		ec, ok := parsed.(*ecdsa.PublicKey)
		if !ok || ec.Curve != elliptic.P256() {
			return nil, errors.New("authtoken: only P-256 EC public keys are accepted")
		}
		keys[KeyID(ec)] = ec
	}
	if len(keys) == 0 {
		return nil, errors.New("authtoken: no public key found in PEM data")
	}
	return keys, nil
}

// KeyID returns the kid of a static public key: the hexadecimal SHA-256 digest of its PKIX DER encoding.
func KeyID(key *ecdsa.PublicKey) string {
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// tokenAlg reads the alg header of a compact JWS without verifying anything. The result only selects the
// verification path; the verification itself pins the algorithm again.
func tokenAlg(raw string) string {
	head, _, ok := strings.Cut(raw, ".")
	if !ok {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(head)
	if err != nil {
		return ""
	}
	var h struct {
		Alg string `json:"alg"`
	}
	if json.Unmarshal(b, &h) != nil {
		return ""
	}
	return h.Alg
}

// asymmetric is the process-wide ES256 verifier. It is nil until SetAsymmetricVerifier is called, which keeps
// every token on the HS256 path when no JWKS URL or public key is configured.
var asymmetric atomic.Pointer[AsymmetricVerifier]

// SetAsymmetricVerifier registers the ES256 verifier used by Parse. Passing nil disables ES256 tokens again.
func SetAsymmetricVerifier(v *AsymmetricVerifier) {
	asymmetric.Store(v)
}
