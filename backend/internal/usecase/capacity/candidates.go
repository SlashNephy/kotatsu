package capacity

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"uuid"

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
func (f *Finder) List(ctx context.Context, poolID string, limit int) ([]*Candidate, error) {
	candidates := []*Candidate{}
	mounted := f.store.PoolIDs()
	enabled, err := f.enabled(ctx, poolID, mounted)
	if err != nil || !enabled {
		return candidates, err
	}
	limit = min(limit, MaxCandidates)
	// 消す処理 (Manager.check) と同じく、飛ばした録画が上限に達したら、プールの実体がマウントされていないとみなしてやめる。
	skipped := 0
	for index := int32(0); len(candidates) < limit && skipped < maxDeletionsPerPool; index++ {
		candidate, err := f.at(ctx, poolID, mounted, index)
		if err != nil {
			return nil, err
		}
		if candidate == nil {
			break
		}
		if candidate.skip != nil {
			skipped++

			continue
		}
		candidates = append(candidates, candidate)
	}

	return candidates, nil
}

// enabled は、プール poolID で録画を自動で消すかどうかを返す。
func (f *Finder) enabled(ctx context.Context, poolID string, mounted []string) (bool, error) {
	rows, err := sqlc.New(f.db).ListStoragePools(ctx)
	if err != nil {
		return false, fmt.Errorf("failed to list storage pools: %w", err)
	}
	for i := range rows {
		if rows[i].ID == poolID {
			return rows[i].MinFreeBytes > 0 && slices.Contains(mounted, poolID), nil
		}
	}

	return false, nil
}

// at は、プール poolID で消せる録画のうち、古いほうから index 番目 (0 から数える) を返す。なければ nil を返す。
//
// このプールに録画ファイルが 1 つも見つからない録画は、消してもこのプールの空きが増えないので、飛ばす理由を付けて返す。プールの実体が
// マウントされず、空のディレクトリを計測しているときに、録画の記録を消し続けないようにするためである (#513)。
// 録画ファイルを消せない録画も、記録だけを消すことになるので、同じく飛ばす。
func (f *Finder) at(ctx context.Context, poolID string, mounted []string, index int32) (*Candidate, error) {
	rows, err := sqlc.New(f.db).ListDeletableRecordings(ctx, sqlc.ListDeletableRecordingsParams{
		PoolID: poolID, Mounted: mounted, MaxCount: 1, Skip: index,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list deletable recordings: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil //nolint:nilnil // 候補がなくなったことを表す。
	}
	size, err := f.size(ctx, rows[0].ID, poolID)
	if errors.Is(err, errNotRemovable) || errors.Is(err, errNotFound) {
		return &Candidate{RecordingID: rows[0].ID, Size: 0, skip: err}, nil
	}
	if err != nil {
		return nil, err
	}

	return &Candidate{RecordingID: rows[0].ID, Size: size, skip: nil}, nil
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
