//go:build darwin

package power

import "time"

// ScheduledWakeExists は、IOKit を読み込み、at の起こす予約が OS に残っているかを返す。
func ScheduledWakeExists(at time.Time) (bool, error) {
	k, err := loadIOKit()
	if err != nil {
		return false, err
	}

	return k.exists(at)
}
