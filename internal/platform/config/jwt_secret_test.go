package config

import "testing"

func TestValidateJWTSecret(t *testing.T) {
	tests := []struct {
		name       string
		secret     string
		production bool
		wantErr    bool
	}{
		{name: "production refuses the default", secret: DefaultJWTSecret, production: true, wantErr: true},
		{name: "production refuses an empty secret", secret: "", production: true, wantErr: true},
		{name: "production refuses a blank secret", secret: "   ", production: true, wantErr: true},
		{name: "production accepts a real secret", secret: "s3cr3t-from-the-vault", production: true},
		{name: "development keeps the default", secret: DefaultJWTSecret, production: false},
		{name: "development accepts an empty secret", secret: "", production: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := AuthConfig{JWTSecret: tt.secret}.validateJWTSecret(tt.production)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateJWTSecret() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestLoadRefusesDefaultJWTSecretInProduction(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("JWT_SECRET", DefaultJWTSecret)
	if _, err := Load(); err == nil {
		t.Fatal("Load accepted the default JWT secret in production")
	}

	t.Setenv("JWT_SECRET", "production-secret-value")
	if _, err := Load(); err != nil {
		t.Fatalf("Load rejected a real JWT secret in production: %v", err)
	}
}

func TestLoadKeepsDefaultJWTSecretInDevelopment(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("JWT_SECRET", DefaultJWTSecret)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load in development: %v", err)
	}
	if cfg.Auth.JWTSecret != DefaultJWTSecret {
		t.Fatalf("JWTSecret = %q, want the default", cfg.Auth.JWTSecret)
	}
}
