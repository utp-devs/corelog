package app

import (
	"errors"

	"github.com/jhonsferg/corelog/internal/platform/authtoken"
	"github.com/jhonsferg/corelog/internal/platform/config"
)

// configureAccessTokens enables verification of ES256 access tokens issued by the external auth service. With
// neither JWT_JWKS_URL nor JWT_PUBLIC_KEYS_PEM set nothing is registered and every token is verified as HS256, as
// before. Both variables at once are refused, so the source of truth is never ambiguous.
func configureAccessTokens(cfg config.AuthConfig) error {
	if cfg.JWTJWKSURL == "" && cfg.JWTPublicKeysPEM == "" {
		authtoken.SetAsymmetricVerifier(nil)
		return nil
	}
	if cfg.JWTJWKSURL != "" && cfg.JWTPublicKeysPEM != "" {
		return errors.New("config: set only one of JWT_JWKS_URL and JWT_PUBLIC_KEYS_PEM")
	}

	var keys authtoken.KeySource
	if cfg.JWTJWKSURL != "" {
		jwks, err := authtoken.NewJWKSKeys(cfg.JWTJWKSURL)
		if err != nil {
			return err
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
