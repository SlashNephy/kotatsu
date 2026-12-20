package rule

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

// markPattern は、番組名に付く放送の種類の記号 ([新]、【再】、(字) など)。
// 括弧の中が、囲み文字のテーブルの内容 (domain.BracketMarkWords) と (他) に限って取り除く。番組名の一部の括弧は残す。
// [前] と [後] (前編と後編) や [劇場版] は、別の番組を見分ける語なので取り除かない。
var markPattern = regexp.MustCompile(`[\[【(（](?:` + domain.BracketMarkWords() + `|他)[\]】)）]`)

// TitleKey は、重複の回避に使う番組名のキーを返す (設計書 4.4)。
//
// 🈟 や 🈑 のような ARIB の囲み文字は、NFKC で「新」や「字」に分解されて番組名と区別できなくなるので、正規化の前に取り除く。
// ただし、🈜 と 🈝 (前編と後編) は取り除かず、正規化で [前] と [後] にして残す。括弧で書いた [前] と [後] と同じキーにするためである。
// その後、NFKC で表記をそろえ、[新] や【再】のような記号を取り除き、空白をまとめる。
// 話数は残す。話数まで取り除くと、2 話目以降がすべて録画済みと判定されてしまうからである。
func TitleKey(name string) string {
	// 括弧の記号と同じく空白に置き換え、前後の語がつながらないようにする。
	name = strings.Map(func(r rune) rune {
		if isEnclosedMark(r) {
			return ' '
		}

		return r
	}, name)
	name = domain.Normalize(name)
	name = markPattern.ReplaceAllString(name, " ")

	return strings.Join(strings.FieldsFunc(name, unicode.IsSpace), " ")
}

// isEnclosedMark はキーから取り除く ARIB の囲み文字 (Enclosed Alphanumeric Supplement と Enclosed Ideographic Supplement の文字と、
// テーブルにある ⚿ のようなほかの範囲の文字) かどうかを返す。
// 🈜 と 🈝 は前編と後編を見分けるので取り除かない。
func isEnclosedMark(r rune) bool {
	if r == '\U0001F21C' || r == '\U0001F21D' {
		return false
	}

	return (r >= 0x1F100 && r <= 0x1F2FF) || domain.IsEnclosedCharacter(r)
}

// ReplacedProgramName は、予約を作ったときの番組名 reserved と、録り終えたときの番組名 name を比較し、番組が別の番組に差し替わって、
// 本来の番組が録画されなかったとみなせば、本来の番組名を返す (#2908)。そうでなければ nil を返す。
// 囲み文字 ([新] など) と、全角と半角のような書き方の違いは比較しない (TitleKey)。延長や繰り下げのような、番組名の変わらない変更も差し替えとみなさない。
// 放送されなかった録画 (notBroadcast) は、その記録で伝えるので、ここでは nil を返す。予約を作ったときの番組名がなければ (時刻予約など) nil。
func ReplacedProgramName(reserved *string, name string, notBroadcast bool) *string {
	if reserved == nil || notBroadcast {
		return nil
	}
	// 番組名のない番組 (番組表がまだ届いていないなど) を予約したときは、比較する番組名がないとみなす。
	key := TitleKey(*reserved)
	if key == "" || key == TitleKey(name) {
		return nil
	}

	return reserved
}
