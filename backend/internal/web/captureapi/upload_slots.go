package captureapi

import (
	"context"
	"sync"
	"uuid"
)

// uploadSlots は、同時に本文を読み込むキャプチャの数を、ユーザーごとに MaxConcurrentUploads までに抑える。
// 画像は読み終えるまでメモリに置くので、途中で止まったアップロードを並べられても、メモリを使い切らないようにするためである。
type uploadSlots struct {
	mu sync.Mutex
	// users は、アップロードしているか、枠が空くのを待っているユーザーの枠。
	users map[uuid.UUID]*userUploadSlots
}

// userUploadSlots は、1 人のユーザーの枠。
type userUploadSlots struct {
	slots chan struct{}
	// uploads は、このユーザーの、読み込んでいるアップロードと待っているアップロードの数。0 になったら uploadSlots.users から消す。
	uploads int
}

func newUploadSlots() *uploadSlots {
	return &uploadSlots{mu: sync.Mutex{}, users: map[uuid.UUID]*userUploadSlots{}}
}

// acquire は、userID の枠が空くのを待って確保し、枠を返す関数を返す。ctx が終わったら、確保せずに ctx のエラーを返す。
func (s *uploadSlots) acquire(ctx context.Context, userID uuid.UUID) (func(), error) {
	user := s.join(userID)
	select {
	case user.slots <- struct{}{}:
	case <-ctx.Done():
		s.leave(userID, user)

		return nil, ctx.Err()
	}

	return func() {
		<-user.slots
		s.leave(userID, user)
	}, nil
}

// join は、userID の枠を返し、そのアップロードの数を 1 増やす。
func (s *uploadSlots) join(userID uuid.UUID) *userUploadSlots {
	s.mu.Lock()
	defer s.mu.Unlock()

	user, ok := s.users[userID]
	if !ok {
		user = &userUploadSlots{slots: make(chan struct{}, MaxConcurrentUploads), uploads: 0}
		s.users[userID] = user
	}
	user.uploads++

	return user
}

// leave は、user のアップロードの数を 1 減らし、アップロードがなくなったユーザーの枠を消す。
func (s *uploadSlots) leave(userID uuid.UUID, user *userUploadSlots) {
	s.mu.Lock()
	defer s.mu.Unlock()

	user.uploads--
	if user.uploads == 0 {
		delete(s.users, userID)
	}
}
