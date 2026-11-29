package app

import (
	"testing"

	"github.com/jhonsferg/corelog/internal/platform/authtoken"
	"github.com/jhonsferg/corelog/internal/platform/config"
)

func TestConfigureAccessTokensStartup(t *testing.T) {
	t.Cleanup(func() { authtoken.SetAsymmetricVerifier(nil) })

	for _, tc := range []struct {
		name    string
		cfg     config.AuthConfig
		wantErr bool
	}{
		{"nothing configured keeps HS256 only", config.AuthConfig{}, false},
		{"allowed host with a plain http URL", config.AuthConfig{
			JWTJWKSURL:              "http://corelog-service-auth:8080/.well-known/jwks.json",
			JWTJWKSHTTPAllowedHosts: "corelog-service-auth",
		}, false},
		{"allowed hosts without a URL are refused", config.AuthConfig{
			JWTJWKSHTTPAllowedHosts: "corelog-service-auth",
		}, true},
		{"plain http without the allowlist is refused", config.AuthConfig{
			JWTJWKSURL: "http://corelog-service-auth:8080/.well-known/jwks.json",
		}, true},
		{"malformed allowlist entry is refused", config.AuthConfig{
			JWTJWKSURL:              "https://auth.example.com/jwks",
			JWTJWKSHTTPAllowedHosts: "*.corelog",
		}, true},
		{"URL and static keys together are refused", config.AuthConfig{
			JWTJWKSURL:       "https://auth.example.com/jwks",
			JWTPublicKeysPEM: "-----BEGIN PUBLIC KEY-----",
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := configureAccessTokens(tc.cfg)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}
