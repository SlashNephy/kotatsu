package query

import "github.com/SlashNephy/kotatsu/internal/infra/database"

// IsDatabaseDown は、err が、DB に接続できないか、DB が止まりかけているか起動しているところであることによるエラーかどうかを返す (#2814)。
// 問い合わせ自体は正しいので、DB が戻ってからやり直せば通る。DB に直接触れない web が、ほかのエラーと見分けるのに使う。
func IsDatabaseDown(err error) bool {
	return database.IsServerDown(err)
}

// IsDatabaseUnreachable は、err が、DB に届かないか、DB が止まりかけていることによるエラーかどうかを返す。問い合わせの途中で接続が切れたときも含む。
// ほかのサーバーとの通信の失敗も DB のものとみなすので、DB だけに問い合わせた処理のエラーに使う。混ざるなら IsDatabaseDown を使う。
func IsDatabaseUnreachable(err error) bool {
	return database.IsUnavailable(err)
}
