package animerecord

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
)

// aniListDate は、AniList の日付。月や日の決まっていない日付もある。
type aniListDate struct {
	Year  *int `json:"year"`
	Month *int `json:"month"`
	Day   *int `json:"day"`
}

// compare は、日付の早い順に並べる。分からない部分のある日付は、分かっている日付より後にする。
func (d *aniListDate) compare(other *aniListDate) int {
	if d == nil {
		d = new(aniListDate)
	}
	if other == nil {
		other = new(aniListDate)
	}
	part := func(value *int) int {
		if value == nil {
			return math.MaxInt
		}

		return *value
	}

	return cmp.Or(
		cmp.Compare(part(d.Year), part(other.Year)), cmp.Compare(part(d.Month), part(other.Month)), cmp.Compare(part(d.Day), part(other.Day)),
	)
}

// ambiguous は、compare で並べた日付 d と、その次の日付 next の、どちらが先かを決められないかを返す。
// 同じ日付か、分かっているところまで同じなら決められない。年が分からない日付は、分かっている日付より後と決める。
func (d *aniListDate) ambiguous(next *aniListDate) bool {
	if d.compare(next) == 0 {
		return true
	}
	if next == nil || next.Year == nil || *d.Year != *next.Year {
		return false
	}

	return next.Month == nil || (*d.Month == *next.Month && next.Day == nil)
}

// splitWorks は、作品 workIDs と、トークンの持ち主のリストの項目を取得する。
// AniList にない作品があれば、話数を振り分けられないので、ErrPermanent を包んで返す。
func (a *AniList) splitWorks(ctx context.Context, token string, workIDs []int32) ([]*aniListMedia, error) {
	var data struct {
		Page *struct {
			Works []*aniListMedia `json:"splitWorks"`
		} `json:"Page"`
	}
	const query = `query ($ids: [Int]) { Page(perPage: 50) { splitWorks: media(id_in: $ids, type: ANIME) {
  id siteUrl episodes startDate { year month day } mediaListEntry { progress status }
} } }`
	if err := postGraphQL(ctx, a.client, a.clock, a.endpoints.GraphQLURL, token, query, map[string]any{keyIDs: workIDs}, &data); err != nil {
		return nil, err
	}
	found := map[int32]*aniListMedia{}
	if data.Page != nil {
		for _, media := range data.Page.Works {
			if media != nil {
				found[media.ID] = media
			}
		}
	}
	works := make([]*aniListMedia, 0, len(workIDs))
	for _, id := range workIDs {
		media, ok := found[id]
		if !ok {
			return nil, fmt.Errorf("%w: work %d is not on AniList", ErrPermanent, id)
		}
		works = append(works, media)
	}

	return works, nil
}

// splitAniListEpisode は、1 つの TID に対応する作品 works から、通しの話数のエピソードを放送した作品と、その作品での話数を返す (設計書 3.8)。
// 放送の始まった順に並べ、全話数を順に引いて決める。1 話だけの作品は、ほかに続きものの作品があれば、特番とみなして除く。
// 決められなければ、ほかの作品の進み具合を変えないよう、ErrPermanent を包んで返す。
func splitAniListEpisode(works []*aniListMedia, episode *Episode) (*aniListMedia, float64, error) {
	if episode.Number == nil {
		return nil, 0, fmt.Errorf("%w: the episode number is unknown", ErrPermanent)
	}
	candidates := slices.DeleteFunc(slices.Clone(works), func(media *aniListMedia) bool { return media.Episodes != nil && *media.Episodes == 1 })
	switch len(candidates) {
	case 0:
		candidates = slices.Clone(works)
	case 1:
		return candidates[0], *episode.Number, nil
	}
	if err := sortAniListByStart(candidates); err != nil {
		return nil, 0, err
	}
	number := *episode.Number
	for i, media := range candidates {
		if media.Episodes == nil || *media.Episodes <= 0 {
			if i < len(candidates)-1 {
				return nil, 0, fmt.Errorf("%w: the number of episodes of work %d is unknown", ErrPermanent, media.ID)
			}

			return media, number, nil
		}
		// 総集編の 12.5 話のようなエピソードは、その前のエピソードと同じ作品にする。
		if math.Floor(number) <= float64(*media.Episodes) {
			return media, number, nil
		}
		number -= float64(*media.Episodes)
	}

	return nil, 0, fmt.Errorf("%w: the episode number exceeds the episodes of the works", ErrPermanent)
}

// sortAniListByStart は、works を放送の始まった順に並べる。始まりの年が分からない作品は、これから放送するものとみなして最後にする。
// 順を決められない作品があれば、ErrPermanent を包んで返す。
func sortAniListByStart(works []*aniListMedia) error {
	slices.SortStableFunc(works, func(a, b *aniListMedia) int { return a.StartDate.compare(b.StartDate) })
	for i, media := range works[1:] {
		if works[i].StartDate.ambiguous(media.StartDate) {
			return fmt.Errorf("%w: the order of works %d and %d is unknown", ErrPermanent, works[i].ID, media.ID)
		}
	}

	return nil
}
