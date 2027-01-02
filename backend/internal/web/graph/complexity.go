package graph

import (
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/web/graph/generated"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

const (
	// heavyFieldComplexity は、番組の検索や番組表のような重いフィールドの複雑度。DefaultMaxComplexity の中に 3 つまでしか並べられない。
	heavyFieldComplexity = 300
	// siteSearchListComplexity は、ヘッダーの検索 (siteSearch) で、ルールと予約を探すフィールドの複雑度。DefaultMaxComplexity の中に 13 個までしか並べられない。
	// 画面は番組、録画、ルール、予約を 1 回でまとめて探すので、heavyFieldComplexity で数えると、画面のクエリが上限を超える。
	siteSearchListComplexity = 75
	// complexityPageSize は、一覧の複雑度を数えるときの、件数の単位。一覧の子の複雑度は、この件数ごとに 1 回足す (#2825)。
	complexityPageSize = 10
	// maxComplexityPageItems は、一覧の複雑度を数えるときの、件数の上限。どの一覧も、これを超える件数は受け付けない。
	// 大きすぎる件数で、掛け算があふれないようにする。
	maxComplexityPageItems = 200
	// unpagedListItems は、件数を受け取らない一覧 (番組表やサービスの一覧など) を、何件とみなして数えるか。
	unpagedListItems = 100
	// elementReadComplexity は、要素ごとに DB を読むフィールドの複雑度。complexityPageSize 件の一覧で選ぶと、1 件の読み出しが 1 になる。
	// 一覧で選べる要素ごとの読み出しは、DefaultMaxComplexity の回数までになる。
	elementReadComplexity = complexityPageSize
	// heavyElementReadComplexity は、要素ごとに何度も DB を読むか、多くの行を探すフィールドの複雑度。番組表の番組ごとには選べない。
	heavyElementReadComplexity = 10 * elementReadComplexity
)

// pages は、first 件の一覧が、complexityPageSize 件の何回分かを、切り上げて返す。範囲の外の件数は、リゾルバーが拒む。
func pages(first int) int {
	return (min(max(first, 1), maxComplexityPageItems) + complexityPageSize - 1) / complexityPageSize
}

// listComplexity は、first 件を返す一覧の複雑度を返す。base は、件数によらない分。
func listComplexity(base, childComplexity, first int) int {
	return base + childComplexity*pages(first)
}

// setComplexity は、重いフィールドの複雑度を決める (設計書 9.1)。
// どのフィールドも 1 と数えると、エイリアスで並べて、1 回のリクエストで多数実行させられる (#541)。
func setComplexity(c *generated.ComplexityRoot) {
	setHeavyFieldComplexity(c)
	setListComplexity(c)
	setElementReadComplexity(c)
}

// setHeavyFieldComplexity は、1 回で多くの行を読むか、長く動くフィールドを重く数える。
func setHeavyFieldComplexity(c *generated.ComplexityRoot) {
	// 番組の検索とルールのプレビューは、候補を照合し終えるまで最長 15 秒動くので、重く数える。
	c.Query.SearchPrograms = func(childComplexity int, _ model.ProgramConditionsInput, _ *model.ArchiveRangeInput, first int, _ *string) int {
		return listComplexity(heavyFieldComplexity, childComplexity, first)
	}
	c.Query.PreviewRule = func(childComplexity int, _ model.RuleInput, first int, _ *string) int {
		return listComplexity(heavyFieldComplexity, childComplexity, first)
	}
	// 録画をキーワードや字幕の文で探すときは、番組の検索と同じ枠で、候補を照合し終えるまで動く (#2368)。
	c.Query.Recordings = func(childComplexity int, first int, _ *string, filter *model.RecordingFilter, _ model.RecordingOrder) int {
		if searchesRecordingText(filter) {
			return listComplexity(heavyFieldComplexity, childComplexity, first)
		}

		return listComplexity(1, childComplexity, first)
	}
	// タイムシフトの番組を字幕の文で探すときも、録画と同じ枠で、バッファの字幕のすべてを照らす (#3277)。
	c.Query.TimeshiftCaptionSearch = func(childComplexity int, _ []*model.CaptionKeywordInput, _ match.KeywordMatch, _ *string) int {
		return listComplexity(heavyFieldComplexity, childComplexity, unpagedListItems)
	}
	// 重複でスキップした番組は、照合と同じ計算を、これから放送する番組の全体に走らせる (#2368)。
	c.Query.SkippedDuplicates = func(childComplexity int) int {
		return listComplexity(heavyFieldComplexity, childComplexity, unpagedListItems)
	}
	// ライブラリの名前の検索は、ライブラリを最大 5 万件たどるか、Google Drive の API を呼ぶ (#2368)。
	c.Query.LibrarySearch = func(childComplexity int, _, _, _ string) int {
		return heavyFieldComplexity + childComplexity
	}
	// 番組表は、最長 8 日分の番組を読み、番組ごとに子のフィールドを解決する (#2368)。
	c.Query.Guide = func(childComplexity int, _, _ time.Time, _ []string, _ *string) int {
		return listComplexity(heavyFieldComplexity, childComplexity, unpagedListItems)
	}
	// ヘッダーの検索の番組と録画は、searchPrograms とキーワードで探す recordings と同じ検索を走らせる。
	searchField := func(childComplexity int, first int) int {
		return listComplexity(heavyFieldComplexity, childComplexity, first)
	}
	c.SiteSearch.Programs = searchField
	c.SiteSearch.Recordings = searchField
	// ヘッダーの検索のライブラリは、保存先プールを除くライブラリのすべてで、librarySearch と同じ検索を走らせる (#2802)。
	c.SiteSearch.LibraryFiles = searchField
	// ヘッダーの検索のルールと予約は、first の件数によらず、一覧をまとめて読んでから語で絞り込む。
	listField := func(childComplexity int, first int) int {
		return listComplexity(siteSearchListComplexity, childComplexity, first)
	}
	c.SiteSearch.Rules = listField
	c.SiteSearch.WatchRules = listField
	c.SiteSearch.Reservations = listField
	c.SiteSearch.WatchReservations = listField
}

// setListComplexity は、一覧の子のフィールドを、件数に応じて数える (#2825)。
func setListComplexity(c *generated.ComplexityRoot) {
	c.Query.Reservations = func(
		childComplexity int, _, _ time.Time, _ []domain.AssignmentState, _ []domain.ReservationKind, _ *bool, _ *string, first int, _ *string,
	) int {
		return listComplexity(1, childComplexity, first)
	}
	c.Query.RuleConnection = func(childComplexity int, first int, _ *string) int {
		return listComplexity(1, childComplexity, first)
	}
	c.Query.ContinueWatching = func(childComplexity int, first int) int {
		return listComplexity(1, childComplexity, first)
	}
	c.Query.Notifications = func(childComplexity int, first int, _ *string, _ bool, _ []domain.NotificationKind) int {
		return listComplexity(1, childComplexity, first)
	}
	c.Query.Captures = func(childComplexity int, first int, _, _ *string) int {
		return listComplexity(1, childComplexity, first)
	}
	c.Query.CaptionScenes = func(childComplexity int, first int, _, _ *string) int {
		return listComplexity(1, childComplexity, first)
	}
	c.Query.AuditEvents = func(childComplexity int, first int, _ *string, _ *model.AuditEventFilter) int {
		return listComplexity(1, childComplexity, first)
	}
	c.Query.Jobs = func(childComplexity int, _ model.JobState, first int, _ *string) int {
		return listComplexity(1, childComplexity, first)
	}
	c.Query.Services = func(childComplexity int, _, _ bool) int {
		return listComplexity(1, childComplexity, unpagedListItems)
	}
	// 件数を受け取らないほかの一覧のうち、要素ごとに DB を読むフィールドを選べるもの。
	unpaged := func(childComplexity int) int {
		return listComplexity(1, childComplexity, unpagedListItems)
	}
	c.Query.PinnedServices = unpaged
	c.Query.TimeshiftServices = unpaged
	c.Query.CaptionKeywords = unpaged
	c.CaptionKeyword.Services = unpaged
	c.Query.WatchReservations = unpaged
	c.Query.Users = unpaged
	c.GuideView.Services = unpaged
	c.ProgramConditions.Services = unpaged
	c.ProgramConditions.ExcludeServices = unpaged
}

// setElementReadComplexity は、要素ごとに DB かファイルを読むフィールドを重く数える (#2825)。
// dataloader でまとめて読むフィールドは、件数によらない回数で読むので、1 と数える。
func setElementReadComplexity(c *generated.ComplexityRoot) {
	read := func(childComplexity int) int {
		return elementReadComplexity + childComplexity
	}
	c.Recording.StreamQuality = read
	c.Recording.CMSections = read
	c.Recording.CMDetection = read
	c.Recording.AutoCaptions = read
	c.Recording.AutoCaptionsStatus = read
	c.Recording.LiveStats = read
	c.Recording.Rule = read
	c.Recording.AnimeEpisodes = read
	c.Recording.WatchFrame = read
	c.Program.RelayedTo = read
	c.Service.TimeshiftPrograms = read
	c.Service.TimeshiftBuffer = read
	c.Service.VideoFormat = read
	c.DramaEpisode.Watched = read
	c.DramaSeries.WatchStatus = read
	c.User.AvatarURL = read

	heavyRead := func(childComplexity int) int {
		return heavyElementReadComplexity + childComplexity
	}
	// 続きの放送は、録画ごとに、シリーズの放送、予約、録画履歴を探す。
	c.Recording.NextEpisodes = heavyRead
	// ルールのキーワードは、番組ごとに、同じサービスの番組名を部分一致で探す。
	c.Program.RuleKeyword = heavyRead
}
