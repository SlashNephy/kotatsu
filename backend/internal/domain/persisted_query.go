package domain

import "time"

// PersistedQuery は、DB に登録された、画面が使う GraphQL のクエリ (#2830、設計書 9.1)。
type PersistedQuery struct {
	Body string
	// RegisteredAt は、tenban がこのクエリを最後に登録した、DB の時計での時刻。
	RegisteredAt time.Time
}
