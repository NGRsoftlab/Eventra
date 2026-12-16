package placeholder

import "time"

func nowSeed() int64 {
	return time.Now().UnixNano()
}
