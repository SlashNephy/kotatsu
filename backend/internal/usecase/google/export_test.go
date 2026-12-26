package google

import "time"

// SetTokenTimeout は、トークンの API の 1 回の問い合わせの時間の上限を変える。
func (s *Service) SetTokenTimeout(d time.Duration) {
	s.tokenTimeout = d
}
