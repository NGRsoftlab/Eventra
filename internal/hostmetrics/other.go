//go:build !linux

package hostmetrics

import "time"

func (c *Collector) fill(s *Snapshot, _ time.Time) {
	s.Partial = true
	s.Detail = "подробные метрики хоста собираются только на Linux"
}
