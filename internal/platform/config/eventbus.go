package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// EventBusConfig selects the messaging adapter. Memory is the default and needs no infrastructure.
type EventBusConfig struct {
	// Driver (EVENTBUS_DRIVER) is "memory" (default), "postgres" or "nats".
	Driver string `env:"EVENTBUS_DRIVER" envDefault:"memory"`
	// NATSURL (NATS_URL) is the server address used by the nats driver.
	NATSURL string `env:"NATS_URL" envDefault:"nats://localhost:4222"`
	// NATSStream (NATS_STREAM) is the JetStream stream that holds the events.
	NATSStream string `env:"NATS_STREAM" envDefault:"COREDOMAIN"`
	// NATSDuplicateWindow (NATS_DUPLICATE_WINDOW) is how long the server remembers a message ID.
	NATSDuplicateWindow time.Duration `env:"NATS_DUPLICATE_WINDOW" envDefault:"2m"`
	// NATSUser and NATSPassword (NATS_USER, NATS_PASSWORD) authenticate with user and password.
	NATSUser     string `env:"NATS_USER"`
	NATSPassword string `env:"NATS_PASSWORD"`
	// NATSToken (NATS_TOKEN) authenticates with a token. Do not combine it with user and password.
	NATSToken string `env:"NATS_TOKEN"`
	// NATSConnectTimeout (NATS_CONNECT_TIMEOUT) bounds the connection and the stream setup.
	NATSConnectTimeout time.Duration `env:"NATS_CONNECT_TIMEOUT" envDefault:"5s"`
}

var natsStreamPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Validate checks the selected driver and, for nats, its settings.
func (e EventBusConfig) Validate() error {
	switch strings.ToLower(strings.TrimSpace(e.Driver)) {
	case "", "memory", "postgres":
		return nil
	case "nats":
		return e.validateNATS()
	default:
		return fmt.Errorf("config: EVENTBUS_DRIVER must be memory, postgres or nats, got %q", e.Driver)
	}
}

func (e EventBusConfig) validateNATS() error {
	u, err := url.Parse(e.NATSURL)
	if err != nil || u.Host == "" {
		return fmt.Errorf("config: NATS_URL must be a URL such as nats://host:4222")
	}
	switch u.Scheme {
	case "nats", "tls", "ws", "wss":
	default:
		return fmt.Errorf("config: NATS_URL scheme must be nats, tls, ws or wss")
	}
	if !natsStreamPattern.MatchString(e.NATSStream) {
		return fmt.Errorf("config: NATS_STREAM may only contain letters, digits, '-' and '_'")
	}
	if e.NATSDuplicateWindow <= 0 {
		return fmt.Errorf("config: NATS_DUPLICATE_WINDOW must be positive")
	}
	if e.NATSConnectTimeout <= 0 {
		return fmt.Errorf("config: NATS_CONNECT_TIMEOUT must be positive")
	}
	if e.NATSToken != "" && (e.NATSUser != "" || e.NATSPassword != "") {
		return fmt.Errorf("config: set either NATS_TOKEN or NATS_USER and NATS_PASSWORD, not both")
	}
	if (e.NATSUser == "") != (e.NATSPassword == "") {
		return fmt.Errorf("config: NATS_USER and NATS_PASSWORD must be set together")
	}
	return nil
}

// String redacts the NATS credentials, so logging the configuration never shows them.
func (e EventBusConfig) String() string {
	return fmt.Sprintf("EventBusConfig{Driver:%s NATSURL:%s NATSStream:%s NATSDuplicateWindow:%s NATSConnectTimeout:%s credentials:redacted}",
		e.Driver, e.NATSURL, e.NATSStream, e.NATSDuplicateWindow, e.NATSConnectTimeout)
}
