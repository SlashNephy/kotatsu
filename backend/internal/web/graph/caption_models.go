package graph

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/usecase/captionmodel"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// captionsConfig は、字幕の自動生成の設定を返す。渡されていなければ、場所を書いていない設定とみなす。
func (r *Resolver) captionsConfig() *config.Captions {
	if r.captions == nil {
		return &config.Captions{WhisperCommand: "", WhisperModel: "", VADCommand: "", VADModel: ""}
	}

	return r.captions
}

// captionModelSlots は、字幕の自動生成のモデルの置き場所を、種類ごとに返す (#1682)。管理者だけが使える。
func (r *Resolver) captionModelSlots(ctx context.Context) ([]*model.CaptionModelSlot, error) {
	if _, _, err := r.administratorActor(ctx, "only administrators can manage caption models"); err != nil {
		return nil, err
	}

	return r.loadCaptionModelSlots(ctx)
}

func (r *Resolver) loadCaptionModelSlots(ctx context.Context) ([]*model.CaptionModelSlot, error) {
	statuses, err := captionmodel.Statuses(ctx, r.db, r.dataDir, r.captionsConfig())
	if err != nil {
		return nil, err
	}
	slots := make([]*model.CaptionModelSlot, 0, len(statuses))
	for _, s := range statuses {
		slots = append(slots, captionModelSlot(s))
	}

	return slots, nil
}

// captionModelSlot は、種類 kind の置き場所を返す。
func (r *Resolver) captionModelSlot(ctx context.Context, kind captionmodel.Kind) (*model.CaptionModelSlot, error) {
	slots, err := r.loadCaptionModelSlots(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range slots {
		if s.Kind == kind {
			return s, nil
		}
	}

	return nil, fmt.Errorf("unknown caption model kind: %s", kind)
}

// downloadCaptionModel は、一覧のモデル id をダウンロードするジョブを入れ、監査ログに残す (#1682)。
func (r *Resolver) downloadCaptionModel(ctx context.Context, id string) (*model.CaptionModelSlot, error) {
	_, actor, err := r.administratorActor(ctx, "only administrators can manage caption models")
	if err != nil {
		return nil, err
	}
	m, ok := captionmodel.Lookup(id)
	if !ok {
		return nil, NewError(CodeBadUserInput, "unknown caption model")
	}
	if r.jobs == nil {
		return nil, errors.New("the job client is not configured")
	}
	err = captionmodel.RequestDownload(ctx, r.db, r.jobs, r.recorder, actor, m)
	if errors.Is(err, captionmodel.ErrAlreadyDownloading) {
		return nil, NewError(CodeConflict, err.Error())
	}
	if err != nil {
		return nil, err
	}

	return r.captionModelSlot(ctx, m.Kind)
}

// cancelCaptionModelDownload は、種類 kind の終えていないダウンロードを取り消し、監査ログに残す (#1682)。
func (r *Resolver) cancelCaptionModelDownload(ctx context.Context, kind captionmodel.Kind) (*model.CaptionModelSlot, error) {
	_, actor, err := r.administratorActor(ctx, "only administrators can manage caption models")
	if err != nil {
		return nil, err
	}
	if r.jobAdmin == nil {
		return nil, errJobsUnavailable
	}
	err = captionmodel.Cancel(ctx, r.db, r.jobAdmin, r.recorder, actor, kind)
	if errors.Is(err, captionmodel.ErrNotFound) {
		return nil, NewError(CodeNotFound, "no caption model is being downloaded")
	}
	if err != nil {
		return nil, err
	}

	return r.captionModelSlot(ctx, kind)
}

// deleteCaptionModel は、データディレクトリの既定の場所から、種類 kind のモデルを消し、監査ログに残す (#1682)。
// データディレクトリは、nekonote と同じものを tenban にもマウントする (設計書 5.6)。
func (r *Resolver) deleteCaptionModel(ctx context.Context, kind captionmodel.Kind) (*model.CaptionModelSlot, error) {
	_, actor, err := r.administratorActor(ctx, "only administrators can manage caption models")
	if err != nil {
		return nil, err
	}
	err = captionmodel.Delete(ctx, r.db, r.recorder, actor, r.dataDir, kind)
	switch {
	case errors.Is(err, captionmodel.ErrNoDataDir):
		return nil, NewError(CodeConflict, "the data directory is not configured")
	case errors.Is(err, captionmodel.ErrDownloading):
		return nil, NewError(CodeConflict, "the caption model is being downloaded")
	case errors.Is(err, captionmodel.ErrNotFound):
		return nil, NewError(CodeNotFound, "no caption model is placed")
	case err != nil:
		return nil, err
	}

	return r.captionModelSlot(ctx, kind)
}

// captionModelSlot は、種類ごとの状態を GraphQL の形にする。
func captionModelSlot(s *captionmodel.Status) *model.CaptionModelSlot {
	slot := &model.CaptionModelSlot{
		Kind: s.Kind, State: s.State, Installed: nil, Download: nil, Overridden: s.Overridden, Models: []*model.CaptionModel{},
	}
	for _, m := range captionmodel.Catalog() {
		if m.Kind == s.Kind {
			slot.Models = append(slot.Models, captionModel(&m))
		}
	}
	if i := s.Installed; i != nil {
		slot.Installed = &model.InstalledCaptionModel{Model: nil, Size: i.Size, InstalledAt: i.InstalledAt}
		if i.Model != nil {
			slot.Installed.Model = captionModel(i.Model)
		}
	}
	if d := s.Download; d != nil {
		slot.Download = &model.CaptionModelDownload{Model: nil, Running: d.Running, Failed: d.Failed, Progress: nil}
		if d.Model != nil {
			slot.Download.Model = captionModel(d.Model)
		}
		if p := d.Progress; p != nil {
			slot.Download.Progress = &model.JobProgress{Ratio: p.Ratio, RemainingSeconds: nil, UpdatedAt: p.UpdatedAt}
			if p.Remaining != nil {
				slot.Download.Progress.RemainingSeconds = new(int(p.Remaining.Round(time.Second).Seconds()))
			}
		}
	}

	return slot
}

func captionModel(m *captionmodel.Model) *model.CaptionModel {
	return &model.CaptionModel{
		ID: m.ID, Kind: m.Kind, Name: m.Name, Size: m.Size, Sha256: m.SHA256, License: m.License, URL: m.URL, Recommended: m.Recommended,
	}
}
