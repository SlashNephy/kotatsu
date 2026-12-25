package animerecord

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/oauth2"

	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
)

const (
	// aniListWebURL は、AniList の画面のオリジン。利用者を認可の画面へ送り出し、トークンを引き換える。
	aniListWebURL = "https://anilist.co"
	// aniListGraphQLURL は、AniList の GraphQL の API。
	aniListGraphQLURL = "https://graphql.anilist.co"
	// aniListCurrent は、AniList のリストの状態の「見てる」。
	aniListCurrent = "CURRENT"
	// aniListCompleted は、AniList のリストの状態の「見た」。
	aniListCompleted = "COMPLETED"
)

// AniList は、AniList への記録先。エピソードごとではなく、何話まで見たか (progress) を持つ。
type AniList struct {
	client    *http.Client
	clock     clock.Clock
	endpoints *Endpoints
	webURL    string
}

var _ Destination = new(AniList)

// NewAniList は AniList を返す。baseURL が空でなければ、すべての問い合わせをそのオリジンへ向ける (検証用)。
func NewAniList(client *http.Client, clk clock.Clock, baseURL string) *AniList {
	endpoints := &Endpoints{
		AuthURL: aniListWebURL + "/api/v2/oauth/authorize", TokenURL: aniListWebURL + "/api/v2/oauth/token",
		RevokeURL: "", GraphQLURL: aniListGraphQLURL,
	}
	webURL := aniListWebURL
	if baseURL != "" {
		base := strings.TrimRight(baseURL, "/")
		endpoints = &Endpoints{
			AuthURL: base + "/api/v2/oauth/authorize", TokenURL: base + "/api/v2/oauth/token", RevokeURL: "", GraphQLURL: base + "/graphql",
		}
		webURL = base
	}

	return &AniList{client: client, clock: clk, endpoints: endpoints, webURL: webURL}
}

func (a *AniList) Name() string { return DestinationAniList }

func (a *AniList) AuthCodeURL(app *App, redirectURI, state, verifier string) string {
	return oauth2Config(app, a.endpoints, redirectURI, nil).AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))
}

func (a *AniList) Exchange(ctx context.Context, app *App, redirectURI, code, verifier string) (string, error) {
	return exchange(ctx, a.client, oauth2Config(app, a.endpoints, redirectURI, nil), code, verifier)
}

func (a *AniList) AccountName(ctx context.Context, token string) (string, error) {
	var data struct {
		Viewer *struct {
			Name string `json:"name"`
		} `json:"Viewer"`
	}
	if err := postGraphQL(ctx, a.client, a.clock, a.endpoints.GraphQLURL, token, `query { Viewer { name } }`, map[string]any{}, &data); err != nil {
		return "", err
	}
	if data.Viewer == nil {
		return "", fmt.Errorf("%w: AniList returned no viewer", ErrPermanent)
	}

	return data.Viewer.Name, nil
}

// Revoke は何もしない。AniList は、トークンを取り消す API を持たない。利用者は、AniList の設定の画面から連携を外す。
func (a *AniList) Revoke(context.Context, *App, string) error {
	return nil
}

// WorkIDs は、作品の AniList の ID を、重複を除いて返す。Annict の複数の作品が、AniList では 1 つの作品のことがある。
func (a *AniList) WorkIDs(works []*anime.Work) []int32 {
	ids := []int32{}
	for _, work := range works {
		if work.AniListID != nil && !slices.Contains(ids, *work.AniListID) {
			ids = append(ids, *work.AniListID)
		}
	}

	return ids
}

// aniListMedia は、AniList の作品と、トークンの持ち主のリストの項目。
type aniListMedia struct {
	ID             int32   `json:"id"`
	SiteURL        *string `json:"siteUrl"`
	Episodes       *int    `json:"episodes"`
	MediaListEntry *struct {
		Progress *int    `json:"progress"`
		Status   *string `json:"status"`
	} `json:"mediaListEntry"`
	// StartDate は、放送の始まった日。1 つの TID に複数の作品が対応するときだけ取得する。
	StartDate *aniListDate `json:"startDate"`
}

// RecordEpisode は、何話まで見たか (progress) を、今の値より大きいときだけ更新する。見直しで巻き戻さないため。
// 話数のない放送は、1 話だけの作品 (映画など) なら 1 話を見たことにし、ほかは記録できないものとする。
// 作品が複数あれば、通しの話数を振り分けた作品 (splitAniListEpisode) に記録する。
func (a *AniList) RecordEpisode(ctx context.Context, token string, workIDs []int32, episode *Episode, rules *StatusRules) (*Recorded, error) {
	if len(workIDs) == 0 {
		return nil, fmt.Errorf("%w: the work is not on AniList", ErrPermanent)
	}
	if len(workIDs) > 1 {
		works, err := a.splitWorks(ctx, token, workIDs)
		if err != nil {
			return nil, err
		}
		media, number, err := splitAniListEpisode(works, episode)
		if err != nil {
			return nil, err
		}
		recorded, err := a.recordProgress(ctx, token, media, &Episode{Number: &number, Subtitle: episode.Subtitle, First: episode.First, Last: episode.Last}, rules)
		if err != nil {
			return nil, err
		}
		recorded.Episode = &WorkEpisode{WorkID: media.ID, Number: number}

		return recorded, nil
	}
	var data struct {
		Media *aniListMedia `json:"Media"`
	}
	const query = `query ($id: Int) { Media(id: $id, type: ANIME) { id siteUrl episodes mediaListEntry { progress status } } }`
	if err := postGraphQL(ctx, a.client, a.clock, a.endpoints.GraphQLURL, token, query, map[string]any{"id": workIDs[0]}, &data); err != nil {
		return nil, err
	}
	if data.Media == nil {
		return nil, fmt.Errorf("%w: the work is not on AniList", ErrPermanent)
	}

	return a.recordProgress(ctx, token, data.Media, episode, rules)
}

// aniListWishlistChunk は、見たいリストを 1 回に引く数。AniList の MediaListCollection の perChunk の上限。
const aniListWishlistChunk = 500

// Wishlist は、AniList で PLANNING か CURRENT にした作品の 1 ページを返す (#928)。
// MediaListCollection はユーザーを指して取得するので、cursor が空なら、トークンの持ち主の ID だけを取得し、作品のないページを返す。
// 1 回の呼び出しで 1 回だけ問い合わせ、次の問い合わせとの間は、呼ぶ側で空けるためである。
// cursor は「ユーザー ID:チャンクの番号」の形にする。
func (a *AniList) Wishlist(ctx context.Context, token, cursor string) (*WishlistPage, error) {
	if cursor == "" {
		userID, err := a.viewerID(ctx, token)
		if err != nil {
			return nil, err
		}

		return &WishlistPage{Entries: []*WishlistEntry{}, Next: aniListWishlistCursor(userID, 1)}, nil
	}
	userID, chunk, err := parseAniListWishlistCursor(cursor)
	if err != nil {
		return nil, err
	}
	const query = `query ($userId: Int, $chunk: Int, $perChunk: Int) {
  MediaListCollection(userId: $userId, type: ANIME, status_in: [PLANNING, CURRENT], chunk: $chunk, perChunk: $perChunk) {
    hasNextChunk lists { entries {
      status progress
      media { id title { native romaji } episodes season seasonYear coverImage { extraLarge large } }
    } }
  } }`
	var data struct {
		MediaListCollection *struct {
			HasNextChunk bool `json:"hasNextChunk"`
			Lists        []*struct {
				Entries []*struct {
					Status   string                `json:"status"`
					Progress *int32                `json:"progress"`
					Media    *aniListWishlistMedia `json:"media"`
				} `json:"entries"`
			} `json:"lists"`
		} `json:"MediaListCollection"`
	}
	variables := map[string]any{"userId": userID, "chunk": chunk, "perChunk": aniListWishlistChunk}
	if err := postGraphQL(ctx, a.client, a.clock, a.endpoints.GraphQLURL, token, query, variables, &data); err != nil {
		return nil, err
	}
	page := &WishlistPage{Entries: []*WishlistEntry{}, Next: ""}
	if data.MediaListCollection == nil {
		return page, nil
	}
	for _, list := range data.MediaListCollection.Lists {
		if list == nil {
			continue
		}
		for _, entry := range list.Entries {
			if entry == nil || entry.Media == nil {
				continue
			}
			var status string
			switch entry.Status {
			case "PLANNING":
				status = WishlistWannaWatch
			case aniListCurrent:
				status = WishlistWatching
			default:
				continue
			}
			page.Entries = append(page.Entries, aniListWishlistEntry(entry.Media, status, entry.Progress))
		}
	}
	if data.MediaListCollection.HasNextChunk {
		page.Next = aniListWishlistCursor(userID, chunk+1)
	}

	return page, nil
}

// aniListWishlistMedia は、見たいリストの作品。
type aniListWishlistMedia struct {
	ID         int32              `json:"id"`
	Title      *aniListMediaTitle `json:"title"`
	Episodes   *int32             `json:"episodes"`
	Season     *string            `json:"season"`
	SeasonYear *int32             `json:"seasonYear"`
	CoverImage *struct {
		ExtraLarge *string `json:"extraLarge"`
		Large      *string `json:"large"`
	} `json:"coverImage"`
}

// aniListWishlistEntry は、AniList のリストの作品を、見たいリストの作品にする。AniList は次に見るエピソードを持たない。
func aniListWishlistEntry(media *aniListWishlistMedia, status string, progress *int32) *WishlistEntry {
	entry := &WishlistEntry{
		WorkID: media.ID, Status: status, Title: aniListTitle(media.Title), NextEpisode: nil, Progress: nil,
		EpisodesCount: positive(media.Episodes), SeasonYear: positive(media.SeasonYear), SeasonName: seasonName(media.Season), ImageURL: "",
	}
	if progress != nil && *progress >= 0 {
		entry.Progress = progress
	}
	// 高画質の画像 (extraLarge) を先に選ぶ (#1315)。
	if media.CoverImage != nil {
		for _, url := range []*string{media.CoverImage.ExtraLarge, media.CoverImage.Large} {
			if url != nil && strings.TrimSpace(*url) != "" {
				entry.ImageURL = strings.TrimSpace(*url)

				break
			}
		}
	}

	return entry
}

// aniListMediaTitle は、AniList の作品名。
type aniListMediaTitle struct {
	Native *string `json:"native"`
	Romaji *string `json:"romaji"`
}

// aniListTitle は、作品名を、日本語の名前 (native) を先に選んで返す。
func aniListTitle(title *aniListMediaTitle) string {
	if title == nil {
		return ""
	}
	if title.Native != nil && strings.TrimSpace(*title.Native) != "" {
		return strings.TrimSpace(*title.Native)
	}
	if title.Romaji != nil {
		return strings.TrimSpace(*title.Romaji)
	}

	return ""
}

// aniListFollowingPage は、フォロー中のユーザーのリストの項目を 1 回に引く数。AniList の 1 ページの上限。
const aniListFollowingPage = 50

// aniListFollowingStatus は、AniList の状態を、FollowingWatched などにする。知らない状態なら空を返す。
func aniListFollowingStatus(status string) string {
	switch status {
	case aniListCurrent:
		return FollowingWatching
	case "PLANNING":
		return FollowingWannaWatch
	case aniListCompleted:
		return FollowingWatched
	case "DROPPED":
		return FollowingStopWatching
	case "PAUSED":
		return FollowingOnHold
	case "REPEATING":
		return FollowingRepeating
	default:
		return ""
	}
}

// aniListFollowingEntry は、フォロー中のユーザーのリストの項目。
type aniListFollowingEntry struct {
	Status   string   `json:"status"`
	Progress *int32   `json:"progress"`
	Notes    *string  `json:"notes"`
	Score    *float64 `json:"score"`
	User     *struct {
		Name   string `json:"name"`
		Avatar *struct {
			Large *string `json:"large"`
		} `json:"avatar"`
	} `json:"user"`
	Media *struct {
		Episodes *int32 `json:"episodes"`
	} `json:"media"`
}

// viewing は、項目を視聴状況にする。ユーザーがいないか、知らない状態なら nil を返す。
func (e *aniListFollowingEntry) viewing() *FollowingViewing {
	if e == nil || e.User == nil {
		return nil
	}
	status := aniListFollowingStatus(e.Status)
	if status == "" {
		return nil
	}
	viewing := &FollowingViewing{
		Destination: DestinationAniList, Username: e.User.Name, Name: e.User.Name, AvatarURL: "", Status: status,
		Progress: positive(e.Progress), EpisodesCount: nil, Score: nil, Notes: "",
	}
	if e.User.Avatar != nil && e.User.Avatar.Large != nil {
		viewing.AvatarURL = strings.TrimSpace(*e.User.Avatar.Large)
	}
	if e.Media != nil {
		viewing.EpisodesCount = positive(e.Media.Episodes)
	}
	if e.Score != nil && *e.Score > 0 {
		viewing.Score = e.Score
	}
	if e.Notes != nil {
		viewing.Notes = strings.TrimSpace(*e.Notes)
	}

	return viewing
}

// FollowingViewings は、トークンの持ち主がフォローしている人のリストのうち、作品 workIDs の項目の 1 ページを返す。
// 作品を 1 つずつ引くので、cursor は「作品の添字:ページの番号」にする。
func (a *AniList) FollowingViewings(ctx context.Context, token string, workIDs []int32, cursor string) (*FollowingPage, error) {
	page := &FollowingPage{Viewings: []*FollowingViewing{}, Next: ""}
	if len(workIDs) == 0 {
		return page, nil
	}
	work, number, err := parseFollowingCursor(cursor, len(workIDs))
	if err != nil {
		return nil, err
	}
	const query = `query ($mediaId: Int!, $page: Int!, $perPage: Int!) {
  Page(page: $page, perPage: $perPage) {
    mediaList(type: ANIME, mediaId: $mediaId, isFollowing: true) {
      status progress notes score(format: POINT_10_DECIMAL)
      user { name avatar { large } }
      media { episodes }
    }
    pageInfo { hasNextPage }
  }
}`
	var data struct {
		Page *struct {
			MediaList []*aniListFollowingEntry `json:"mediaList"`
			PageInfo  struct {
				HasNextPage bool `json:"hasNextPage"`
			} `json:"pageInfo"`
		} `json:"Page"`
	}
	variables := map[string]any{"mediaId": workIDs[work], "page": number, "perPage": aniListFollowingPage}
	if err := postGraphQL(ctx, a.client, a.clock, a.endpoints.GraphQLURL, token, query, variables, &data); err != nil {
		return nil, err
	}
	hasNext := false
	if data.Page != nil {
		hasNext = data.Page.PageInfo.HasNextPage
		for _, entry := range data.Page.MediaList {
			if viewing := entry.viewing(); viewing != nil {
				page.Viewings = append(page.Viewings, viewing)
			}
		}
	}
	switch {
	case hasNext:
		page.Next = strconv.Itoa(work) + ":" + strconv.Itoa(number+1)
	case work+1 < len(workIDs):
		page.Next = strconv.Itoa(work+1) + ":1"
	}

	return page, nil
}

// recordProgress は、作品 media のリストの項目に、episode まで見たことを書く。
func (a *AniList) recordProgress(ctx context.Context, token string, media *aniListMedia, episode *Episode, rules *StatusRules) (*Recorded, error) {
	watched, err := aniListEpisode(media, episode)
	if err != nil {
		return nil, err
	}
	current, status := 0, WorkStatusNone
	if media.MediaListEntry != nil {
		if media.MediaListEntry.Progress != nil {
			current = *media.MediaListEntry.Progress
		}
		status = aniListStatus(media.MediaListEntry.Status)
	}
	variables := map[string]any{"mediaId": media.ID}
	if watched > current {
		variables["progress"] = watched
	}
	if next, ok := NextStatus(rules, episode.First, episode.Last, status); ok {
		variables["status"] = aniListCurrent
		if next == WorkStatusWatched {
			variables["status"] = aniListCompleted
		}
	}
	// 進めた話数と状態は 1 回の SaveMediaListEntry で送る。話数は今より大きいときだけ進めるので、送り直しても二重にならない。
	recorded := &Recorded{URL: fmt.Sprintf("%s/anime/%d", a.webURL, media.ID), FollowUp: nil, Episode: nil}
	if media.SiteURL != nil && strings.HasPrefix(*media.SiteURL, aniListWebURL+"/") {
		recorded.URL = *media.SiteURL
	}
	if len(variables) == 1 {
		// 見直しなどで、進めるものも変える状態もなければ、送らずに記録したことにする。
		return recorded, nil
	}
	if err := a.save(ctx, token, variables); err != nil {
		return nil, err
	}

	return recorded, nil
}

// viewerID は、トークンの持ち主の、AniList のユーザー ID を取得する。
func (a *AniList) viewerID(ctx context.Context, token string) (int64, error) {
	var data struct {
		Viewer *struct {
			ID int64 `json:"id"`
		} `json:"Viewer"`
	}
	if err := postGraphQL(ctx, a.client, a.clock, a.endpoints.GraphQLURL, token, `query { Viewer { id } }`, map[string]any{}, &data); err != nil {
		return 0, err
	}
	if data.Viewer == nil {
		return 0, fmt.Errorf("%w: AniList returned no viewer", ErrPermanent)
	}

	return data.Viewer.ID, nil
}

// aniListWishlistCursor は、ユーザー userID の見たいリストの、chunk 番目 (1 から) のチャンクを指す cursor を返す。
func aniListWishlistCursor(userID int64, chunk int) string {
	return strconv.FormatInt(userID, 10) + ":" + strconv.Itoa(chunk)
}

// parseAniListWishlistCursor は、見たいリストの cursor から、ユーザー ID とチャンクの番号を返す。
func parseAniListWishlistCursor(cursor string) (int64, int, error) {
	user, next, ok := strings.Cut(cursor, ":")
	userID, userErr := strconv.ParseInt(user, 10, 64)
	chunk, chunkErr := strconv.Atoi(next)
	if !ok || userErr != nil || chunkErr != nil {
		return 0, 0, fmt.Errorf("invalid AniList wishlist cursor %q", cursor)
	}

	return userID, chunk, nil
}

// save は、リストの項目を書く。variables に入れた項目だけを送り、ほかの項目は変えない。
func (a *AniList) save(ctx context.Context, token string, variables map[string]any) error {
	params, args := []string{"$mediaId: Int"}, []string{"mediaId: $mediaId"}
	if _, ok := variables["progress"]; ok {
		params, args = append(params, "$progress: Int"), append(args, "progress: $progress")
	}
	if _, ok := variables["status"]; ok {
		params, args = append(params, "$status: MediaListStatus"), append(args, "status: $status")
	}
	query := fmt.Sprintf("mutation (%s) { SaveMediaListEntry(%s) { id progress status } }", strings.Join(params, ", "), strings.Join(args, ", "))
	var data struct {
		SaveMediaListEntry *struct {
			ID int64 `json:"id"`
		} `json:"SaveMediaListEntry"`
	}
	if err := postGraphQL(ctx, a.client, a.clock, a.endpoints.GraphQLURL, token, query, variables, &data); err != nil {
		return err
	}
	if data.SaveMediaListEntry == nil {
		return fmt.Errorf("%w: AniList did not save the entry", ErrPermanent)
	}

	return nil
}

// aniListEpisode は、記録する話数を返す。話数のない放送は、1 話だけの作品でだけ 1 にする。
func aniListEpisode(media *aniListMedia, episode *Episode) (int, error) {
	if episode.Number == nil {
		if media.Episodes != nil && *media.Episodes == 1 {
			return 1, nil
		}

		return 0, fmt.Errorf("%w: the episode number is unknown", ErrPermanent)
	}
	// 総集編の 12.5 話のようなエピソードは、その前のエピソードまでを見たことにする。
	watched := int(math.Floor(*episode.Number))
	if watched < 1 {
		return 0, fmt.Errorf("%w: the episode number is out of range", ErrPermanent)
	}

	return watched, nil
}

// aniListStatus は、AniList のリストの状態を、記録先によらない状態にする。
func aniListStatus(status *string) WorkStatus {
	if status == nil {
		return WorkStatusNone
	}
	switch *status {
	case aniListCurrent, "REPEATING":
		return WorkStatusWatching
	case aniListCompleted:
		return WorkStatusWatched
	default:
		return WorkStatusNone
	}
}
