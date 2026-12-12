package model

// SiteSearch は、ヘッダーの検索 (設計書 10.3)。種類ごとの結果は、選んだものだけをリゾルバが探す。
type SiteSearch struct {
	// Query は、探した語。前後の空白を除いたもの。
	Query string `json:"query"`
	// Words は、Query を空白で区切った語。スキーマには出さない。
	Words []string `json:"-"`
	// NormalizedWords は、Query を正規化してから空白で区切った語。番組と録画のほかの照合に使う。スキーマには出さない。
	NormalizedWords []string `json:"-"`
}
