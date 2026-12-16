package executor

import (
	"fmt"
	"strings"
	"time"
)

func parseDuration(value string) (time.Duration, error) {
	value = strings.TrimSpace(strings.ToLower(value))
	switch value {
	case "", "0", "0s", "forever", "infinite", "never", "none":
		return 0, nil
	default:
		parsed, err := time.ParseDuration(value)
		if err != nil {
			return 0, fmt.Errorf("duration: %w", err)
		}
		return parsed, nil
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
