package graph

import (
	"context"
	"errors"
	"sync"
	"uuid"
)

// searchSlots は、同時に照合する検索の数を、全体で maxConcurrentSearches まで、ユーザーごとに maxConcurrentSearchesPerUser までに抑える。
// 全体の上限だけでは、1 人が重い検索を送り続けると枠がすべて埋まり、ほかのユーザーが検索できなくなる。
type searchSlots struct {
	// all は、全体の枠。
	all chan struct{}
	mu  sync.Mutex
	// users は、検索しているか、枠が空くのを待っているユーザーの枠。
	users map[uuid.UUID]*userSearchSlots
}

// userSearchSlots は、1 人のユーザーの枠。
type userSearchSlots struct {
	slots chan struct{}
	// searches は、このユーザーの、動いている検索と待っている検索の数。0 になったら searchSlots.users から消す。
	searches int
}

func newSearchSlots() *searchSlots {
	return &searchSlots{all: make(chan struct{}, maxConcurrentSearches), mu: sync.Mutex{}, users: map[uuid.UUID]*userSearchSlots{}}
}

// acquire は、userID の検索の枠が空くのを待って確保し、枠を返す関数を返す。ctx が終わったら、確保せずに ctx のエラーを返す。
// ユーザーの枠を先に確保するので、ユーザーの上限を超えた検索は、全体の枠を待つこともなく、ほかのユーザーの検索を遅らせない。
func (s *searchSlots) acquire(ctx context.Context, userID uuid.UUID) (func(), error) {
	user := s.join(userID)
	select {
	case user.slots <- struct{}{}:
	case <-ctx.Done():
		s.leave(userID, user)

		return nil, ctx.Err()
	}
	select {
	case s.all <- struct{}{}:
	case <-ctx.Done():
		<-user.slots
		s.leave(userID, user)

		return nil, ctx.Err()
	}

	return func() {
		<-s.all
		<-user.slots
		s.leave(userID, user)
	}, nil
}

// join は、userID の枠を返し、その検索の数を 1 増やす。
func (s *searchSlots) join(userID uuid.UUID) *userSearchSlots {
	s.mu.Lock()
	defer s.mu.Unlock()

	user, ok := s.users[userID]
	if !ok {
		user = &userSearchSlots{slots: make(chan struct{}, maxConcurrentSearchesPerUser), searches: 0}
		s.users[userID] = user
	}
	user.searches++

	return user
}

// leave は、user の検索の数を 1 減らし、検索がなくなったユーザーの枠を消す。
func (s *searchSlots) leave(userID uuid.UUID, user *userSearchSlots) {
	s.mu.Lock()
	defer s.mu.Unlock()

	user.searches--
	if user.searches == 0 {
		delete(s.users, userID)
	}
}

// acquireSearchSlot は、ログイン中のユーザーの、番組や録画を照合する検索の枠を確保し、枠を返す関数を返す。
func (r *Resolver) acquireSearchSlot(ctx context.Context) (func(), error) {
	return acquireSlot(ctx, r.searchSlots)
}

// acquireSlot は、ログイン中のユーザーの枠を slots から確保し、枠を返す関数を返す。ctx の期限までに空かなければ、エラーにする。
// セッションやトークンを増やしても枠が増えないよう、ユーザーの ID で数える。
func acquireSlot(ctx context.Context, slots *searchSlots) (func(), error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	release, err := slots.acquire(ctx, principal.UserID)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, NewError(CodeBadUserInput, "too many searches are running; try again later")
	}

	return release, err
}
