package executor

import (
	"time"

	"epsgen/internal/config"
)

func TargetFromConfig(cfg Config) (config.TargetConfig, time.Duration, time.Duration, error) {
	target, interval, duration, err := TargetFromLoadJob(LoadJobConfigFromConfig(cfg))
	if err != nil {
		return config.TargetConfig{}, 0, 0, err
	}
	target.Name = firstNonEmpty(cfg.Name, target.Name)
	return target, interval, duration, nil
}
