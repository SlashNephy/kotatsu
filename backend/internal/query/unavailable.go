package query

import "github.com/SlashNephy/kotatsu/internal/infra/database"

// IsDatabaseDown は、err が、DB に接続できないか、DB が止まりかけているか起動しているところであることによるエラーかどうかを返す (#2814)。
// 問い合わせ自体は正しいので、DB が戻ってからやり直せば通る。DB に直接触れない web が、ほかのエラーと見分けるのに使う。
func IsDatabaseDown(err error) bool {
	return database.IsServerDown(err)
}
