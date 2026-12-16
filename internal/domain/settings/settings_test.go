package settings

import (
	"testing"
	"time"

	"epsgen/internal/cleanup"
	"epsgen/internal/config"
	"epsgen/internal/domain"
)

func TestDefaultsAreValid(t *testing.T) {
	if _, err := Defaults().Validated(); err != nil {
		t.Fatalf("defaults are rejected: %v", err)
	}
}

func TestValidatedRejectsOutOfRangeValues(t *testing.T) {
	cases := map[string]func(Settings) Settings{
		"retention ttl": func(s Settings) Settings {
			s.Retention.Audit = cleanup.Policy{TTL: time.Minute, Interval: time.Hour}
			return s
		},
		"cleanup interval": func(s Settings) Settings {
			s.Retention.GitLabRuns = cleanup.Policy{TTL: time.Hour, Interval: 48 * time.Hour}
			return s
		},
		"ssh idle timeout": func(s Settings) Settings {
			s.SSH.IdleTimeout = time.Second
			return s
		},
		"ssh sessions per user": func(s Settings) Settings {
			s.SSH.MaxSessionsPerUser = 0
			return s
		},
		"ssh upload limit": func(s Settings) Settings {
			s.SSH.MaxUploadBytes = -1
			return s
		},
		"lease ttl": func(s Settings) Settings {
			s.Generation.LeaseTTL = time.Second
			return s
		},
		"lease renew": func(s Settings) Settings {
			s.Generation.LeaseRenew = 0
			return s
		},
		"lease shorter than three renewals": func(s Settings) Settings {
			s.Generation.LeaseTTL = 20 * time.Second
			s.Generation.LeaseRenew = 10 * time.Second
			return s
		},
	}

	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := mutate(Defaults()).Validated(); domain.KindOf(err) != domain.KindInvalid {
				t.Fatalf("expected an invalid error, got %v", err)
			}
		})
	}
}

func TestValidatedKeepsAcceptedValues(t *testing.T) {
	next := Defaults()
	next.Retention.ScriptRuns = cleanup.Policy{TTL: 48 * time.Hour, Interval: 30 * time.Minute}
	next.SSH.MaxUploadBytes = 0

	validated, err := next.Validated()
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if validated.Retention.ScriptRuns.Interval != 30*time.Minute {
		t.Fatalf("script run interval = %s", validated.Retention.ScriptRuns.Interval)
	}
}

func TestValidatedRejectsRampUpOutOfRange(t *testing.T) {
	for _, rampUp := range []time.Duration{0, MinGenerationRampUp - time.Millisecond, MaxGenerationRampUp + time.Second} {
		settings := Defaults()
		settings.Generation.RampUp = rampUp
		if _, err := settings.Validated(); err == nil {
			t.Fatalf("Validated() error = nil for ramp up %s, want a range failure", rampUp)
		}
	}
}

func TestValidatedAcceptsRampUpAtBounds(t *testing.T) {
	for _, rampUp := range []time.Duration{MinGenerationRampUp, MaxGenerationRampUp} {
		settings := Defaults()
		settings.Generation.RampUp = rampUp
		if _, err := settings.Validated(); err != nil {
			t.Fatalf("Validated() error = %v for ramp up %s", err, rampUp)
		}
	}
}

func TestRampUpIsValidatedEvenWhenSmoothStartIsOff(t *testing.T) {
	settings := Defaults()
	settings.Generation.SmoothStart = false
	settings.Generation.RampUp = 0

	if _, err := settings.Validated(); err == nil {
		t.Fatal("Validated() error = nil, want the stored duration to stay valid so the toggle can be flipped back on")
	}
}

func TestDefaultsEnableSmoothStart(t *testing.T) {
	settings := Defaults()
	if !settings.Generation.SmoothStart {
		t.Fatal("smooth start is off by default, that changes today's behaviour")
	}
	if settings.EffectiveRampUp() != config.DefaultGenerationRampUp {
		t.Fatalf("EffectiveRampUp() = %s, want %s", settings.EffectiveRampUp(), config.DefaultGenerationRampUp)
	}
}
