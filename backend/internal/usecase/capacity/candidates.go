package capacity

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
)

const (
	// MaxCandidates は、一度に返す削除候補の数の上限。1 回の確認で消す録画の数の上限と同じにする。
	MaxCandidates = maxDeletionsPerPool
	// segmentKind は、録画ファイル (セグメント) の種類。
	segmentKind = "segment"
	// otherKind は、録画ファイルのうち、インポートした MP4 のような TS 以外のファイルの種類。
	otherKind = "other"
)

var (
	// errNotRemovable は、録画ファイルを消せないことを表す。
	errNotRemovable = errors.New("the recording files cannot be removed")
	// errNotFound は、プールに録画ファイルが 1 つも見つからないことを表す。
	errNotFound = errors.New("the recording files are not found in the storage pool")
)

// Candidate は、空き容量が足りなくなったときに、容量の管理が消す録画。
type Candidate struct {
	RecordingID uuid.UUID
	// Size は、そのプールにある録画ファイルのうち、録画と一緒に消すものの大きさの合計。
	Size int64
	// Watched は、予約した人が見終えた録画として、先に消すかどうか。消す順が古い順のプールでは、いつも false。
	Watched bool
	// skip は、消しても空きが増えないので飛ばす理由。飛ばさないなら nil。
	skip error
}

// Finder は、容量の管理で消す録画を、消す順に探す。画面に出す削除候補と、実際に消す録画が食い違わないよう、どちらもこれを使う。
type Finder struct {
	db    sqlc.DBTX
	store *kago.Store
}

// NewFinder は Finder を返す。store は、このインスタンスにマウントされたプール。
func NewFinder(db sqlc.DBTX, store *kago.Store) *Finder {
	return &Finder{db: db, store: store}
}

// List は、プール poolID の空き容量が足りなくなったときに消す録画を、消す順に、limit 件まで返す。limit は MaxCandidates で頭打ちにする。
// 容量の閾値を設定していないプールと、マウントしていないプールでは、録画を消さないので、空の一覧を返す。
func (f *Finder) List(ctx context.Context, poolID string, limit int32) ([]*Candidate, error) {
	candidates := []*Candidate{}
	mounted := f.store.PoolIDs()
	setting, ok, err := f.setting(ctx, poolID)
	if err != nil {
		return nil, err
	}
	if !ok || setting.MinFreeBytes <= 0 || !slices.Contains(mounted, poolID) {
		return candidates, nil
	}
	// remaining は、limit までに足りない件数。
	remaining := min(limit, MaxCandidates)
	// 続きを読むまでに録画の保護を外す、見終えるなどして並びがずれると、同じ録画をもう一度読むことがあるので、読んだ録画の ID を残し、2 度目は飛ばす。
	seen := map[uuid.UUID]struct{}{}
	// 消す処理 (Manager.check) と同じく、飛ばした録画が上限に達したら、プールの実体がマウントされていないとみなしてやめる。
	offset, skipped := int32(0), 0
	for remaining > 0 && skipped < maxDeletionsPerPool {
		count := remaining
		page, err := f.page(ctx, setting, mounted, offset, count)
		if err != nil {
			return nil, err
		}
		next := offset + count
		for _, candidate := range page {
			offset++
			if _, ok := seen[candidate.RecordingID]; ok {
				continue
			}
			seen[candidate.RecordingID] = struct{}{}
			if candidate.skip != nil {
				skipped++

				continue
			}
			candidates = append(candidates, candidate)
			remaining--
		}
		// 頼んだ件数より少なければ、その先に録画はない。
		if offset < next {
			break
		}
	}

	return candidates, nil
}

// setting は、プール poolID の設定を返す。設定があるかどうかも返す。
func (f *Finder) setting(ctx context.Context, poolID string) (*sqlc.StoragePool, bool, error) {
	rows, err := sqlc.New(f.db).ListStoragePools(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("failed to list storage pools: %w", err)
	}
	for i := range rows {
		if rows[i].ID == poolID {
			return &rows[i], true, nil
		}
	}

	return nil, false, nil
}

// page は、プール setting で消せる録画を、設定した順 (DeletionOrder) に offset 件飛ばして count 件まで返す。count 件より少なければ、その先に録画はない。
//
// このプールに録画ファイルが 1 つも見つからない録画は、消してもこのプールの空きが増えないので、飛ばす理由を付けて返す。プールの実体が
// マウントされず、空のディレクトリを計測しているときに、録画の記録を消し続けないようにするためである (#513)。
// 録画ファイルを消せない録画も、記録だけを消すことになるので、同じく飛ばす。
func (f *Finder) page(ctx context.Context, setting *sqlc.StoragePool, mounted []string, offset, count int32) ([]*Candidate, error) {
	rows, err := sqlc.New(f.db).ListDeletableRecordings(ctx, sqlc.ListDeletableRecordingsParams{
		PoolID: setting.ID, Mounted: mounted, WatchedFirst: setting.DeletionOrder == domain.DeletionOrderWatchedFirst, MaxCount: count, Skip: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list deletable recordings: %w", err)
	}
	page := make([]*Candidate, 0, len(rows))
	for i := range rows {
		size, err := f.size(ctx, rows[i].ID, setting.ID)
		if err != nil && !errors.Is(err, errNotRemovable) && !errors.Is(err, errNotFound) {
			return nil, err
		}
		page = append(page, &Candidate{RecordingID: rows[i].ID, Size: size, Watched: rows[i].Watched, skip: err})
	}

	return page, nil
}

// size は、録画の録画ファイル (セグメントと、TS 以外のファイル) のうち、プール poolID に見つかるものの大きさの合計を返す。
// ほかのプールのファイルは数えない。数えると、セグメントがプールにまたがる録画を、ほかのプールのファイルごと消してしまう (#2307)。
// 録画を消しても残すインポートしたファイル (external) も数えない。
// 1 つも見つからなければ errNotFound を、見つかったファイルのうち消せないものがあれば errNotRemovable を返す。
func (f *Finder) size(ctx context.Context, recordingID uuid.UUID, poolID string) (int64, error) {
	files, err := sqlc.New(f.db).ListRecordingFiles(ctx, recordingID)
	if err != nil {
		return 0, fmt.Errorf("failed to list the recording files: %w", err)
	}
	found, size := false, int64(0)
	for i := range files {
		if files[i].PoolID != poolID || files[i].External || (files[i].Kind != segmentKind && files[i].Kind != otherKind) {
			continue
		}
		path, err := f.store.Path(files[i].PoolID, files[i].Path)
		if err != nil {
			continue
		}
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrPermission) {
			// ディレクトリに入る権限がなければ、あるかどうかも分からず、消せもしない。
			return 0, fmt.Errorf("%w: %w", errNotRemovable, err)
		}
		if err != nil {
			continue
		}
		found = true
		size += info.Size()
		if err := f.store.CheckRemovable(files[i].PoolID, files[i].Path); err != nil {
			return 0, fmt.Errorf("%w: %w", errNotRemovable, err)
		}
	}
	if !found {
		return 0, errNotFound
	}

	return size, nil
}
