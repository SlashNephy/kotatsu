package graph

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/SlashNephy/kotatsu/internal/infra/medialib"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

const (
	// siteSearchLibraryTimeout は、ヘッダーの検索で、ライブラリを探してよい時間。過ぎたら、探し終えたライブラリの結果だけを返す。
	siteSearchLibraryTimeout = 15 * time.Second
	// maxParallelLibrarySearches は、1 回のヘッダーの検索で、並べて探すライブラリの数の上限。
	maxParallelLibrarySearches = 4
)

// librarySearchOutcome は、1 つのライブラリを探した結果。
type librarySearchOutcome struct {
	library medialib.Library
	entries []*medialib.Entry
	// incomplete は、最後まで探せなかったかどうか。
	incomplete bool
}

// siteSearchLibraryFiles は、保存先プールを除くライブラリから、名前に語のすべてを含むファイルを探す (#2802)。
// 保存先プールのファイルは録画の結果と重なるので探さない。読めないライブラリや遅いライブラリがあっても、ほかのライブラリの結果は返す。
func (r *Resolver) siteSearchLibraryFiles(ctx context.Context, s *model.SiteSearch, first int) (*model.SiteSearchLibraryFiles, error) {
	if err := requireWatch(ctx); err != nil {
		return nil, err
	}
	if err := checkSiteSearchFirst(first); err != nil {
		return nil, err
	}
	available, err := r.libraries.Available(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list the libraries: %w", err)
	}
	outcomes := make([]*librarySearchOutcome, 0, len(available))
	for _, l := range available {
		if l.Kind() != medialib.KindPool {
			outcomes = append(outcomes, &librarySearchOutcome{library: l, entries: []*medialib.Entry{}, incomplete: false})
		}
	}
	if len(outcomes) == 0 {
		return &model.SiteSearchLibraryFiles{Hits: []*model.SiteSearchLibraryHit{}, HasMore: false, IncompleteLibraries: []string{}}, nil
	}

	searchCtx, cancel := context.WithTimeout(ctx, siteSearchLibraryTimeout)
	defer cancel()
	// 遅いライブラリが番組と録画の検索を待たせないよう、枠を分ける。
	release, err := acquireSlot(searchCtx, r.librarySearchSlots)
	if err != nil {
		return nil, err
	}
	defer release()
	var eg errgroup.Group
	eg.SetLimit(maxParallelLibrarySearches)
	for _, outcome := range outcomes {
		eg.Go(func() error {
			r.searchLibraryForSite(searchCtx, outcome, s.Query, first)

			return nil
		})
	}
	_ = eg.Wait()
	// 画面を閉じるなどで取りやめた検索は、探せなかったライブラリとして扱わない。
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return toSiteSearchLibraryFiles(outcomes, first), nil
}

// searchLibraryForSite は、outcome のライブラリを探し、結果を outcome に入れる。
func (r *Resolver) searchLibraryForSite(ctx context.Context, outcome *librarySearchOutcome, q string, first int) {
	searcher, ok := outcome.library.(medialib.Searcher)
	if !ok {
		return
	}
	// 続きがあるかが分かるよう、1 件多く探す。
	entries, truncated, err := searcher.Search(ctx, "", q, first+1)
	if err != nil {
		outcome.incomplete = true
		if errors.Is(ctx.Err(), context.Canceled) {
			// 画面を閉じるなどで取りやめたときは、失敗として記録しない。
			return
		}
		r.logger.WarnContext(ctx, "failed to search a library", slog.String("library", outcome.library.Name()), slog.Any("error", err))

		return
	}
	outcome.entries = entries
	// 件数の上限に届かずに打ち切ったなら、たどる数の上限に届いている。
	outcome.incomplete = truncated && len(entries) <= first
}

// toSiteSearchLibraryFiles は、ライブラリごとの結果から first 件を選ぶ。1 つのライブラリで埋まらないよう、ライブラリから 1 件ずつ順に選び、
// ライブラリの順に並べる。
func toSiteSearchLibraryFiles(outcomes []*librarySearchOutcome, first int) *model.SiteSearchLibraryFiles {
	result := &model.SiteSearchLibraryFiles{Hits: []*model.SiteSearchLibraryHit{}, HasMore: false, IncompleteLibraries: []string{}}
	total := 0
	for _, outcome := range outcomes {
		total += len(outcome.entries)
		if outcome.incomplete {
			result.IncompleteLibraries = append(result.IncompleteLibraries, outcome.library.Name())
		}
	}
	result.HasMore = total > first

	picked := make([]int, len(outcomes))
	for rest := min(total, first); rest > 0; {
		for i, outcome := range outcomes {
			if rest > 0 && picked[i] < len(outcome.entries) {
				picked[i]++
				rest--
			}
		}
	}
	for i, outcome := range outcomes {
		for _, entry := range outcome.entries[:picked[i]] {
			folders := strings.Split(entry.Path, "/")
			result.Hits = append(result.Hits, &model.SiteSearchLibraryHit{
				Library:     toLibrary(outcome.library),
				Entry:       toPlayableEntry(entry),
				FolderNames: folders[:len(folders)-1],
			})
		}
	}

	return result
}
