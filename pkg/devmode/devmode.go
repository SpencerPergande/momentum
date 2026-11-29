// Package devmode holds the dev-only switches: the startup guard that
// keeps MOMENTUM_DEV_* flags out of prod, and the shared fake clock in the
// NATS KV bucket "dev-clock".
package devmode

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

const (
	// EnvEnv is MOMENTUM_ENV: "dev" or "prod".
	EnvEnv = "MOMENTUM_ENV"
	// DevPrefix starts every dev-only variable.
	DevPrefix = "MOMENTUM_DEV_"
	// EnvAuth registers DevAuthService in identity when "1".
	EnvAuth = "MOMENTUM_DEV_AUTH"
	// EnvClock switches every service to the dev clock when "1".
	EnvClock = "MOMENTUM_DEV_CLOCK"
)

// Guard returns an error when MOMENTUM_ENV is "prod" and any MOMENTUM_DEV_*
// variable is set, even to an empty value. Call it first in main and exit
// on error.
func Guard() error { return GuardEnv(os.Environ()) }

// GuardEnv is Guard over an explicit environment ("KEY=value" entries).
func GuardEnv(environ []string) error {
	var env string
	var dev []string
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		if k == EnvEnv {
			env = v
		}
		if strings.HasPrefix(k, DevPrefix) {
			dev = append(dev, k)
		}
	}
	if env == "prod" && len(dev) > 0 {
		slices.Sort(dev)
		return fmt.Errorf("devmode: %s=prod but dev-only variables are set: %s", EnvEnv, strings.Join(dev, ", "))
	}
	return nil
}

// AuthEnabled reports whether MOMENTUM_DEV_AUTH=1.
func AuthEnabled() bool { return os.Getenv(EnvAuth) == "1" }

// ClockEnabled reports whether MOMENTUM_DEV_CLOCK=1.
func ClockEnabled() bool { return os.Getenv(EnvClock) == "1" }
