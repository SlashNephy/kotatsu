package graph

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	pgx "github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/web/graph/generated"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// HasServices is the resolver for the hasServices field.
func (r *channelTypeResolver) HasServices(ctx context.Context, obj *model.ChannelType) (bool, error) {
	has, err := loadersFrom(ctx).ChannelTypeHasServices.Load(ctx, obj.Type)()
	if err != nil {
		return false, fmt.Errorf("failed to load whether the channel type has services: %w", err)
	}

	return has, nil
}

// Service is the resolver for the service field.
func (r *programResolver) Service(ctx context.Context, obj *model.Program) (*model.Service, error) {
	row, err := loadersFrom(ctx).Services.Load(ctx, obj.ServiceKey)()
	if err != nil {
		return nil, err
	}

	return toService(row), nil
}

// RuleKeyword is the resolver for the ruleKeyword field.
func (r *programResolver) RuleKeyword(ctx context.Context, obj *model.Program) (string, error) {
	return r.ruleKeyword(ctx, obj)
}

// SharedFrom is the resolver for the sharedFrom field.
func (r *programResolver) SharedFrom(ctx context.Context, obj *model.Program) (*model.Service, error) {
	var row *domain.Service
	var err error
	if obj.SharedFromKey != 0 {
		row, err = loadersFrom(ctx).Services.Load(ctx, obj.SharedFromKey)()
	}
	// 元のサービスがまだ同期されていなければ、共有していないものとして扱う。
	if e, ok := errors.AsType[*Error](err); ok && e.Code == CodeNotFound {
		row, err = nil, nil
	}
	if err != nil || row == nil {
		return nil, err
	}

	return toService(row), nil
}

// RelayedTo is the resolver for the relayedTo field.
func (r *programResolver) RelayedTo(ctx context.Context, obj *model.Program) ([]*model.ProgramRelay, error) {
	return r.programRelayedTo(ctx, obj)
}

// Recordings is the resolver for the recordings field.
func (r *programResolver) Recordings(ctx context.Context, obj *model.Program) ([]*model.Recording, error) {
	return r.programRecordings(ctx, obj)
}

// Recorded is the resolver for the recorded field.
func (r *programResolver) Recorded(ctx context.Context, obj *model.Program) (bool, error) {
	return r.programRecorded(ctx, obj)
}

// Node is the resolver for the node field.
func (r *queryResolver) Node(ctx context.Context, id string) (model.Node, error) {
	typeName, raw, err := ParseGlobalID(id)
	if err != nil {
		return nil, NewError(CodeBadUserInput, "invalid ID")
	}

	switch typeName {
	case userType:
		userID, err := uuid.Parse(raw)
		if err != nil {
			return nil, NewError(CodeBadUserInput, "invalid user ID")
		}
		user, err := loadersFrom(ctx).Users.Load(ctx, userID)()
		if err != nil {
			return nil, err
		}

		return toUser(user), nil
	case recordingType:
		recordingID, err := uuid.Parse(raw)
		if err != nil {
			return nil, NewError(CodeBadUserInput, "invalid recording ID")
		}

		return r.recording(ctx, recordingID)
	case serviceType:
		serviceID, err := parseServiceID(raw)
		if err != nil {
			return nil, err
		}
		row, err := loadersFrom(ctx).Services.Load(ctx, serviceID)()
		if err != nil {
			return nil, err
		}

		return toService(row), nil
	case programType:
		serviceID, eventID, err := parseProgramID(raw)
		if err != nil {
			return nil, err
		}
		row, err := r.queries.GetGuideProgram(ctx, query.GetGuideProgramParams{ServiceID: serviceID, EventID: eventID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, NewError(CodeNotFound, "program not found")
		}
		if err != nil {
			return nil, fmt.Errorf("failed to get the program: %w", err)
		}

		return toProgram(&row)
	case archiveType:
		return r.archivedProgram(ctx, raw)
	case reservationType:
		return r.reservation(ctx, id)
	case ruleType:
		return r.rule(ctx, id)
	case ruleGroupType:
		return r.ruleGroup(ctx, id)
	case guideViewType, watchRuleType, captionKeywordType:
		return r.ownNode(ctx, typeName, id)
	default:
		return nil, NewError(CodeBadUserInput, "unknown type "+typeName)
	}
}

// ChannelTypes is the resolver for the channelTypes field.
func (r *queryResolver) ChannelTypes(ctx context.Context, includeDisabled bool) ([]*model.ChannelType, error) {
	rows, err := r.queries.ListChannelTypes(ctx, includeDisabled)
	if err != nil {
		return nil, fmt.Errorf("failed to list channel types: %w", err)
	}
	types := make([]*model.ChannelType, 0, len(rows))
	for i := range rows {
		types = append(types, toChannelType(&rows[i]))
	}

	return types, nil
}

// Services is the resolver for the services field.
func (r *queryResolver) Services(ctx context.Context, includeHidden bool, includeGone bool) ([]*model.Service, error) {
	// 番組表やライブ視聴に出す一覧では、ワンセグやデータ放送のサービスを外す。非表示を選ぶ管理の画面では、すべて返す。
	mediaTypes := domain.MediaServiceTypes()
	if includeHidden {
		mediaTypes = []int64{}
	}
	rows, err := r.queries.ListGuideServices(ctx, query.ListGuideServicesParams{
		IncludeHidden:     includeHidden,
		IncludeGone:       includeGone,
		MediaServiceTypes: mediaTypes,
		IDs:               []int64{},
		Now:               r.clock.Now(),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list services: %w", err)
	}
	services := make([]*model.Service, 0, len(rows))
	for i := range rows {
		services = append(services, toService(&rows[i]))
	}

	return services, nil
}

// Guide is the resolver for the guide field.
func (r *queryResolver) Guide(ctx context.Context, from time.Time, to time.Time, services []string, view *string) ([]*model.GuideRow, error) {
	var guideView *domain.GuideView
	if view != nil {
		var err error
		if guideView, err = r.guideView(ctx, *view); err != nil {
			return nil, err
		}
	}
	if !from.Before(to) || to.Sub(from) > domain.MaxGuideRange {
		return nil, NewError(CodeBadUserInput, "from must be before to, and the range must be at most 8 days and 1 hour")
	}
	// 空の一覧を指定したときは、どのサービスも選ばれていないので、何も返さない。省いたときとは区別する。
	if services != nil && len(services) == 0 {
		return []*model.GuideRow{}, nil
	}
	ids := make([]int64, 0, len(services))
	for _, globalID := range services {
		id, err := parseServiceGlobalID(globalID)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}

	q := r.queries
	// サービスを指定したときは、非表示のサービスも、ワンセグやデータ放送のサービスも返す。
	mediaTypes := domain.MediaServiceTypes()
	if len(ids) > 0 {
		mediaTypes = []int64{}
	}
	// 上流から消えたサービスは、番組が来ないので、指定されても並べない (#1973)。
	serviceRows, err := q.ListGuideServices(ctx, query.ListGuideServicesParams{
		IncludeHidden:     len(ids) > 0,
		IncludeGone:       false,
		MediaServiceTypes: mediaTypes,
		IDs:               ids,
		Now:               r.clock.Now(),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list services: %w", err)
	}
	rows := make([]*model.GuideRow, 0, len(serviceRows))
	byService := make(map[int64]*model.GuideRow, len(serviceRows))
	keys := make([]int64, 0, len(serviceRows))
	for i := range serviceRows {
		row := &model.GuideRow{Service: toService(&serviceRows[i]), Programs: []*model.Program{}}
		rows = append(rows, row)
		byService[serviceRows[i].ID] = row
		keys = append(keys, serviceRows[i].ID)
	}

	programs, err := q.ListProgramsInRange(ctx, query.ListProgramsInRangeParams{ServiceIDs: keys, FromAt: from, ToAt: to, Now: r.clock.Now()})
	if err != nil {
		return nil, fmt.Errorf("failed to list programs: %w", err)
	}
	for i := range programs {
		program, err := toProgram(&programs[i])
		if err != nil {
			return nil, err
		}
		byService[programs[i].ServiceID].Programs = append(byService[programs[i].ServiceID].Programs, program)
	}
	// 過去の時間帯なら、放送が終わった番組 (過去の番組) も足す (#1121、設計書 3.4)。
	if from.Before(r.clock.Now()) {
		if err := r.addArchivedPrograms(ctx, byService, keys, from, to); err != nil {
			return nil, err
		}
	}
	if guideView != nil {
		return r.applyGuideView(rows, guideView)
	}

	return rows, nil
}

// OldestArchivedProgramAt is the resolver for the oldestArchivedProgramAt field.
func (r *queryResolver) OldestArchivedProgramAt(ctx context.Context) (*time.Time, error) {
	startAt, ok, err := r.oldestArchivedProgramAt(ctx)
	if err != nil || !ok {
		return nil, err
	}

	return &startAt, nil
}

// ChannelType is the resolver for the channelType field.
func (r *serviceResolver) ChannelType(ctx context.Context, obj *model.Service) (*model.ChannelType, error) {
	row, err := loadersFrom(ctx).ChannelTypes.Load(ctx, obj.ChannelTypeKey)()
	if err != nil {
		return nil, err
	}

	return toChannelType(row), nil
}

// Jikkyo is the resolver for the jikkyo field.
func (r *serviceResolver) Jikkyo(ctx context.Context, obj *model.Service) (*model.JikkyoChannel, error) {
	return r.serviceJikkyo(ctx, obj), nil
}

// JikkyoChannelID is the resolver for the jikkyoChannelId field.
func (r *serviceResolver) JikkyoChannelID(ctx context.Context, obj *model.Service) (*string, error) {
	return r.serviceJikkyoChannelID(ctx, obj), nil
}

// VideoFormat is the resolver for the videoFormat field.
func (r *serviceResolver) VideoFormat(ctx context.Context, obj *model.Service) (model.VideoFormat, error) {
	return r.serviceVideoFormat(ctx, obj)
}

// ChannelType returns generated.ChannelTypeResolver implementation.
func (r *Resolver) ChannelType() generated.ChannelTypeResolver { return &channelTypeResolver{r} }

// Program returns generated.ProgramResolver implementation.
func (r *Resolver) Program() generated.ProgramResolver { return &programResolver{r} }

// Service returns generated.ServiceResolver implementation.
func (r *Resolver) Service() generated.ServiceResolver { return &serviceResolver{r} }

type (
	channelTypeResolver struct{ *Resolver }
	programResolver     struct{ *Resolver }
	serviceResolver     struct{ *Resolver }
)
