package app

import (
	"errors"
	"log/slog"

	"github.com/jhonsferg/corelog/internal/platform/authtoken"
	"github.com/jhonsferg/corelog/internal/platform/config"
)

// configureAccessTokens enables verification of ES256 access tokens issued by the external auth service. With
// neither JWT_JWKS_URL nor JWT_PUBLIC_KEYS_PEM set nothing is registered and every token is verified as HS256, as
// before. Both variables at once are refused, so the source of truth is never ambiguous.
func configureAccessTokens(cfg config.AuthConfig) error {
	plainHosts, err := authtoken.ParsePlainHTTPHosts(cfg.JWTJWKSHTTPAllowedHosts)
	if err != nil {
		return err
	}
	if len(plainHosts) > 0 && cfg.JWTJWKSURL == "" {
		return errors.New("config: JWT_JWKS_HTTP_ALLOWED_HOSTS is only used with JWT_JWKS_URL")
	}
	if cfg.JWTJWKSURL == "" && cfg.JWTPublicKeysPEM == "" {
		authtoken.SetAsymmetricVerifier(nil)
		return nil
	}
	if cfg.JWTJWKSURL != "" && cfg.JWTPublicKeysPEM != "" {
		return errors.New("config: set only one of JWT_JWKS_URL and JWT_PUBLIC_KEYS_PEM")
	}

	var keys authtoken.KeySource
	if cfg.JWTJWKSURL != "" {
		jwks, err := authtoken.NewJWKSKeys(cfg.JWTJWKSURL, plainHosts...)
		if err != nil {
			return err
		}
		if len(plainHosts) > 0 {
			slog.Info("JWKS plain http allowed for configured hosts", "hosts", plainHosts)
		}
		keys = jwks
	} else {
		static, err := authtoken.ParsePublicKeysPEM(cfg.JWTPublicKeysPEM)
		if err != nil {
			return err
		}
		keys = static
	}

	verifier, err := authtoken.NewAsymmetricVerifier(keys)
	if err != nil {
		return err
	}
	authtoken.SetAsymmetricVerifier(verifier)
	return nil
}
