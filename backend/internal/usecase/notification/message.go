package notification

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/halfwidth"
)

// Message は、イベントを、人が読む 1 行の文にする。画面内の通知一覧や Web Push のように、文で届ける通知先に使う。
// 記法のある通知先 (Discord、Slack の Webhook) には、名前を打ち消す MessageEscaped を使う。
// 日時は、表示のタイムゾーン location で書く。nil なら UTC で書く。payload に材料がなければ、種類だけの文にする。
// 番組名とサービス名は、画面の表示と同じく、全角の英数字を半角にして書く。
func Message(kind domain.NotificationKind, payload map[string]any, location *time.Location) string {
	return MessageEscaped(kind, payload, location, func(text string) string { return text })
}

// MessageEscaped は、Message と同じ文を、番組名とサービス名、局のラインナップの通知の局の名前とチャンネルの種別と識別子を escape で書き換えてから作る。
// これらはユーザーや放送局、チューナーサーバーが決めるので、記法のある通知先 (Discord、Slack) では、その中の記法が効かないようにする。
func MessageEscaped(kind domain.NotificationKind, payload map[string]any, location *time.Location, escape func(string) string) string {
	if location == nil {
		location = time.UTC
	}
	// field は、payload の名前を、escape で書き換えて返す。名前がなければ空にする。
	field := func(key string) string {
		if text := payloadText(payload, key); text != "" {
			return escape(text)
		}

		return ""
	}
	name := field("name")
	// withName は、番組名があれば「番組名」の録画を…の形にし、なければ録画を…の形にする。
	withName := func(text string) string {
		if name == "" {
			return text
		}

		return fmt.Sprintf("「%s」の%s", name, text)
	}

	switch kind {
	case domain.NotificationKindRecordingStarted:
		return withName("録画を始めました")
	case domain.NotificationKindRecordingCompleted:
		return recordingCompletedMessage(payload, name, field, withName)
	case domain.NotificationKindRecordingStopped:
		return withName("録画を中止しました")
	case domain.NotificationKindRecordingFailed:
		return withName("録画に失敗しました") + alternativeMessage(payload, location, escape, "録り直せます")
	case domain.NotificationKindRerecordingAvailable:
		return rerecordingMessage(name, payload, location, escape)
	case domain.NotificationKindReservationConflict:
		text := "チューナーが足りず、録画できない見込みの予約があります"
		if partial, _ := payload["partial"].(bool); partial {
			text = "前の番組の延長で、一部を録画できない見込みの予約があります"
		}
		if detail := conflictDetail(name, field("serviceName"), payload, location); detail != "" {
			text = fmt.Sprintf("%s。%s", text, detail)
		}

		return text + alternativeMessage(payload, location, escape, "録画できます")
	case domain.NotificationKindStorageLow:
		if paused, _ := payload["deletionPaused"].(bool); paused {
			return "保存先の空き容量が足りません。録画を消しても空きが増えないので、古い録画の自動削除を止めています"
		}

		return "保存先の空き容量が足りません"
	case domain.NotificationKindTunerServerUnreachable:
		return "チューナーサーバーに接続できません"
	case domain.NotificationKindWatchReminder:
		return watchReminderMessage(name, field("serviceName"), payload, location)
	case domain.NotificationKindAnimeRecorded, domain.NotificationKindAnimeRecordFailed,
		domain.NotificationKindDramaRecorded, domain.NotificationKindDramaRecordFailed:
		return recordMessage(kind, payload, escape)
	case domain.NotificationKindScrambledRecordings:
		return "スクランブルされたまま録れた録画が続いています。チューナーサーバーの B-CAS カードが読めていない可能性があります"
	case domain.NotificationKindLineupChanged:
		return lineupChangedMessage(payloadText(payload, "kind"), field("channel"), payload, escape)

	default:
		return string(kind)
	}
}

// payloadText は、payload の key の文字列を、全角の英数字を半角にして返す。なければ空にする。
func payloadText(payload map[string]any, key string) string {
	value, _ := payload[key].(string)

	return halfwidth.Convert(value)
}

// conflictDetail は、番組名 name とサービス名 service で、競合した予約を「1/2（金）21:00 NHK総合「番組名」」の形にする。
func conflictDetail(name, service string, payload map[string]any, location *time.Location) string {
	detail := ""
	if raw, ok := payload["startAt"].(string); ok {
		if startAt, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			local := startAt.In(location)
			detail = fmt.Sprintf("%d/%d（%s）%s", local.Month(), local.Day(), weekdayName(local.Weekday()), local.Format("15:04"))
		}
	}
	if service != "" {
		if detail != "" {
			detail += " "
		}
		detail += service
	}
	if name != "" {
		detail += "「" + name + "」"
	}

	return detail
}

// alternativeMessage は、録れなかった番組の別の放送 (設計書 6.2、#3275) を「。同じエピソードを、1/4（月）00:30 NHK総合の放送で録り直せます」の形にし、文の後ろに足す。
// action は、予約のない放送でできること。payload に別の放送がなければ、空にする。
func alternativeMessage(payload map[string]any, location *time.Location, escape func(string) string, action string) string {
	alternative, detail := alternativeDetail(payload, location, escape)
	if detail == "" {
		return ""
	}
	if reserved, _ := alternative["reserved"].(bool); reserved {
		return fmt.Sprintf("。同じエピソードは、%sの放送を予約済みです", detail)
	}

	return fmt.Sprintf("。同じエピソードを、%sの放送で%s", detail, action)
}

// rerecordingMessage は、失敗した録画の再放送が番組表に載ったことを、「録画に失敗した「番組名」を、1/4（月）00:30 NHK総合の放送で録り直せます」の形にする。
func rerecordingMessage(name string, payload map[string]any, location *time.Location, escape func(string) string) string {
	title := "録画に失敗した番組"
	if name != "" {
		title = fmt.Sprintf("録画に失敗した「%s」", name)
	}
	if _, detail := alternativeDetail(payload, location, escape); detail != "" {
		return fmt.Sprintf("%sを、%sの放送で録り直せます", title, detail)
	}

	return title + "を録り直せます"
}

// alternativeDetail は、payload の別の放送と、その日時とサービス名を返す。なければ、nil と空文字列を返す。
func alternativeDetail(payload map[string]any, location *time.Location, escape func(string) string) (map[string]any, string) {
	alternative, _ := payload["alternative"].(map[string]any)
	service := payloadText(alternative, "serviceName")
	if service != "" {
		service = escape(service)
	}

	return alternative, conflictDetail("", service, alternative, location)
}

// weekdayName は、曜日の日本語の略称を返す。
func weekdayName(weekday time.Weekday) string {
	return [...]string{"日", "月", "火", "水", "木", "金", "土"}[weekday]
}

// watchReminderMessage は、視聴予約した番組を「21:00 から NHK総合で「番組名」が始まります」の形にする。
// 放送の数分前に送るので、日付は書かない。
func watchReminderMessage(name, service string, payload map[string]any, location *time.Location) string {
	if name == "" {
		return "視聴予約した番組が始まります"
	}
	text := fmt.Sprintf("「%s」が始まります", name)
	if service != "" {
		text = fmt.Sprintf("%sで%s", service, text)
	}
	if raw, _ := payload["startAt"].(string); raw != "" {
		if startAt, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			text = fmt.Sprintf("%s から %s", startAt.In(location).Format("15:04"), text)
		}
	}

	return text
}

// destinationName は、アニメの記録先の、通知の文に書く名前を返す (#927)。知らない記録先なら「記録先」にする。
func destinationName(destination string) string {
	switch destination {
	case "annict":
		return "Annict"
	case "anilist":
		return "AniList"
	default:
		return "記録先"
	}
}

// animeRecordMessage は、見たアニメの記録を「「作品名」の#3をAnnictに記録しました」の形にする (#927)。
// 記録できなかったときは、理由を添える。
// payload の name は EPG の番組名で、話数やサブタイトルを含むことが多い。そのまま書くと話数が重なるので、
// WorkTitle で作品名にしてから escape で書き換える (#1925)。作品名に話数が残ったときは、話数を重ねて書かない。
func animeRecordMessage(kind domain.NotificationKind, payload map[string]any, escape func(string) string) string {
	destination := destinationName(payloadText(payload, "destination"))
	episodes := payloadText(payload, "episodes")
	subject := "見たアニメ"
	if name := payloadText(payload, "name"); name != "" {
		title := domain.WorkTitle(name)
		if title == "" {
			// 記号だけの番組名のように、作品名が読めないときは、番組名のまま書く。
			title = name
		}
		subject = fmt.Sprintf("「%s」", escape(title))
		if containsEpisodes(title, episodes) {
			episodes = ""
		}
	}
	if episodes != "" {
		subject += "の" + episodes
	}
	if kind == domain.NotificationKindAnimeRecorded {
		return fmt.Sprintf("%sを%sに記録しました", subject, destination)
	}
	text := fmt.Sprintf("%sを%sに記録できませんでした", subject, destination)
	if reason := payloadText(payload, "reason"); reason != "" {
		text += "（" + reason + "）"
	}

	return text
}

// containsEpisodes は、作品名 title に、話数 episodes (「#1、#2」の形) のすべてが、#3、第3話、(3) のどれかの形で書かれているかを返す。
// WorkTitle が話数を除けない番組名 (「アニメ #3」など) で、話数を重ねて書かないために使う。数で比較するので、#03 は #3 と同じとし、#12 は #1 と見なさない。
func containsEpisodes(title, episodes string) bool {
	if episodes == "" {
		return false
	}
	for episode := range strings.SplitSeq(episodes, "、") {
		number := strings.TrimPrefix(episode, "#")
		if number == "" {
			return false
		}
		quoted := regexp.QuoteMeta(number)
		pattern := regexp.MustCompile(`#\s*0*` + quoted + `(?:[^0-9.]|$)|第0*` + quoted + `[話回]|\(0*` + quoted + `\)`)
		if !pattern.MatchString(title) {
			return false
		}
	}

	return true
}

// recordMessage は、見たアニメとドラマの記録の文を作る (#927、#1649)。
func recordMessage(kind domain.NotificationKind, payload map[string]any, escape func(string) string) string {
	if kind == domain.NotificationKindDramaRecorded || kind == domain.NotificationKindDramaRecordFailed {
		return dramaRecordMessage(kind, escape, payload)
	}

	return animeRecordMessage(kind, payload, escape)
}

// dramaRecordMessage は、見たドラマの記録を「「作品名」のシーズン1 第3話を Simkl に記録しました」の形にする (#1649)。
// payload の name は番組名なので、話数やサブタイトルを除いた作品名にしてから書く (#1925 と同じ)。エピソードは、シーズンと話数で書く。
// 記録できなかったときは、理由を添える。
func dramaRecordMessage(kind domain.NotificationKind, escape func(string) string, payload map[string]any) string {
	destination := "Simkl"
	if payloadText(payload, "destination") != "simkl" {
		destination = "記録先"
	}
	subject := "見たドラマ"
	name := payloadText(payload, "name")
	// 記号だけの番組名など、作品名を読めなければ、番組名のまま書く (#1925 と同じ)。
	title := domain.WorkTitle(name)
	if title == "" {
		title = name
	}
	if title != "" {
		subject = fmt.Sprintf("「%s」", escape(title))
	}
	if episodes := payloadText(payload, "episodes"); episodes != "" {
		subject += "の" + episodes
	}
	if kind == domain.NotificationKindDramaRecorded {
		return fmt.Sprintf("%sを%sに記録しました", subject, destination)
	}
	text := fmt.Sprintf("%sを%sに記録できませんでした", subject, destination)
	if reason := payloadText(payload, "reason"); reason != "" {
		text += "（" + reason + "）"
	}

	return text
}

// lineupServicesShown は、局のラインナップの通知で、名前を並べる局の数の上限。超えた分は「ほか N 局」とまとめる。
const lineupServicesShown = 5

// lineupChangedMessage は、放送局のラインナップが、チューナーサーバーのチャンネルと食い違ったことを通知する文を作る (#1519)。
// 衛星はネットワーク全体の変化を、地上波 (kind が GR) はチャンネル channel で受かる局の食い違いを書く。数が 0 の項目は書かない。
// 新しい局と終わった局の並び (addedServices、removedServices) があれば局を書き、なければ数を書く (#2034)。
// 並びを載せる前に届いた通知も、数で読めるようにするためである。
// 局の名前は放送局とチューナーサーバーが決めるので、escape で書き換える。
// kind は地上波かを見分けるため、書き換える前の値を受け取り、文に書くときに escape で書き換える。channel は書き換えた値を受け取る。
// 続けて選局できないチャンネル (unreachable) があれば、それを通知する文にする。
func lineupChangedMessage(kind, channel string, payload map[string]any, escape func(string) string) string {
	if channels := texts(payload["unreachable"]); len(channels) > 0 {
		return unreachableMessage(kind, channels, escape)
	}
	counts := make([]string, 0, 2)
	// 局を並べたら、項目の中の「、」と見分けられるよう、項目を「／」でつなぐ。
	separator := "、"
	for _, item := range []struct{ key, servicesKey, label string }{
		{"added", "addedServices", "新しい放送局"}, {"removed", "removedServices", "終わった放送局"},
	} {
		if services := texts(payload[item.servicesKey]); len(services) > 0 {
			counts = append(counts, item.label+": "+lineupServices(services, escape))
			separator = "／"
		} else if n := count(payload[item.key]); n > 0 {
			counts = append(counts, fmt.Sprintf("%s %d", item.label, n))
		}
	}
	detail := ""
	if len(counts) > 0 {
		detail = "（" + strings.Join(counts, separator) + "）"
	}
	if kind == "GR" {
		where := "地上波"
		if channel != "" {
			where = "地上波の " + channel + "ch"
		}

		return where + " で受かる放送局が、チューナーサーバーの登録と食い違っています" + detail + "。再スキャンすれば、新しい放送局を選べるようになります"
	}
	where := "衛星"
	if kind != "" {
		where = escape(kind)
	}

	return where + " のチャンネルが放送で変わりました" + detail + "。チューナーサーバーのチャンネルをスキャンし直してください"
}

// lineupServices は、局の並びを「、」でつなぐ。lineupServicesShown を超えた分は「ほか N 局」とまとめる。
// 名前の全角の英数字は、ほかの通知と同じく半角にしてから、escape で書き換える。
func lineupServices(services []string, escape func(string) string) string {
	shown := make([]string, 0, min(len(services), lineupServicesShown)+1)
	for _, service := range services[:min(len(services), lineupServicesShown)] {
		shown = append(shown, escape(halfwidth.Convert(service)))
	}
	if rest := len(services) - lineupServicesShown; rest > 0 {
		shown = append(shown, fmt.Sprintf("ほか %d 局", rest))
	}

	return strings.Join(shown, "、")
}

// unreachableMessage は、チャンネル種別 kind のチャンネル channels の選局が続けて失敗していることを通知する文を作る (#1519)。
// チャンネル種別とチャンネルの識別子はチューナーサーバーが決めるので、局の名前と同じく escape で書き換える (#2376)。
func unreachableMessage(kind string, channels []string, escape func(string) string) string {
	names := make([]string, 0, len(channels))
	for _, channel := range channels {
		names = append(names, escape(channel))
	}
	if kind == "GR" {
		for i, name := range names {
			names[i] = name + "ch"
		}

		return "地上波の " + strings.Join(names, "・") + " の選局が続けて失敗しています。" +
			"周波数が変わったのなら、チューナーサーバーで地上波を再スキャンすれば選局できるようになります"
	}

	return escape(kind) + " の " + strings.Join(names, "・") + " の選局が続けて失敗しています。" +
		"放送で変わったのなら、チューナーサーバーのチャンネルをスキャンし直せば選局できるようになります"
}

// texts は、payload の文字列の配列を読む。DB から読み直した payload では []any で、作ったばかりの payload では []string で届く。
func texts(value any) []string {
	switch values := value.(type) {
	case []string:
		return values
	case []any:
		result := make([]string, 0, len(values))
		for _, v := range values {
			if text, ok := v.(string); ok {
				result = append(result, text)
			}
		}

		return result
	default:
		return []string{}
	}
}

// count は、payload の数を読む。DB から読み直した payload では float64 で、作ったばかりの payload では int で届く。
func count(value any) int {
	switch n := value.(type) {
	case float64:
		return int(n)
	case int:
		return n
	default:
		return 0
	}
}

// recordingCompletedMessage は、録画の完了の通知の文を作る。放送されなかった録画、予約した番組が差し替わった録画 (#2908)、
// スクランブルされたまま録れた録画 (#1517) は、そのことを伝える。
func recordingCompletedMessage(payload map[string]any, name string, field func(string) string, withName func(string) string) string {
	if notBroadcast, _ := payload["notBroadcast"].(bool); notBroadcast {
		text := "予約した番組は、予定の時間に放送されませんでした"
		if name != "" {
			text = fmt.Sprintf("「%s」は、予定の時間に放送されませんでした", name)
		}
		if aired := field("airedName"); aired != "" {
			text += fmt.Sprintf("。放送されていたのは「%s」です", aired)
		}

		return text
	}

	text := "録画が終わりました"
	if warning, _ := payload["scrambleWarning"].(bool); warning {
		// スクランブルされたまま録れた録画は、失敗にしないので、完了の通知に警告を添える (#1517)。
		text = "録画が終わりましたが、映像と音声がスクランブルされたままです"
	}
	if replaced := field("replacedProgramName"); replaced != "" {
		// 予約した番組が別の番組に差し替わり、本来の番組は録画されなかった (#2908)。
		text += fmt.Sprintf("。予約していた「%s」は録画されていません", replaced)
	}

	return withName(text)
}
