package faketuner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SlashNephy/kotatsu/internal/lib/clock"
)

const (
	// priorityHeader は、Mirakurun がチューナーの優先度を受け取るヘッダー。
	priorityHeader = "X-Mirakurun-Priority"
	// streamChunkSize と streamInterval で、TS を流す速さを決める (おおよそ 6.5 MB/s)。
	streamChunkSize = 188 * 348
	streamInterval  = 10 * time.Millisecond
	// cutOpenDelay と cutDelay は、CutPreviousOnNextOpen で、前のストリームを止めてから新しいストリームの応答を返すまでの時間と、
	// 応答を返してから前のストリームを切るまでの時間。どちらも、受け手が前のデータを読み終え、応答を受け取るのに十分な長さにする。
	cutOpenDelay  = 500 * time.Millisecond
	cutDelay      = time.Second
	versionString = "3.9.0-faketuner"
)

// TunerConfig はチューナーの設定。
type TunerConfig struct {
	Name string
	// Types は、このチューナーが受信できるチャンネル種別。
	Types []string
	// IsRemote は、チューナーサーバーが、ほかのチューナーサーバーから借りているチューナーかどうか。
	IsRemote bool
	// IsFault は、故障の状態かどうか。
	IsFault bool
}

// Options は Server の設定。
type Options struct {
	Channels []*Channel
	Programs []*Program
	Tuners   []*TunerConfig
	// TS は、サービスストリームで繰り返し流す TS。空なら null パケットを流す。
	TS    []byte
	Clock clock.Clock
}

// Server はモックのチューナーサーバー。http.Handler として使う。
type Server struct {
	mux   *http.ServeMux
	ts    []byte
	clock clock.Clock

	mu       sync.Mutex
	channels []*Channel
	// missing は、サービスの一覧から外しているサービスの ID (#1973)。
	missing     map[int64]bool
	programs    map[int64]*Program
	tuners      []*tunerState
	subscribers map[chan *Event]struct{}
	// cutPrevious は、CutPreviousOnNextOpen を呼んだサービスの ID ごとの、前のストリームを切ったら閉じるチャネル。
	cutPrevious map[int64]chan struct{}
	// logs は、/api/log で返す、受けたリクエストの最後の maxLogLines 行 (Mirakurun と同じ形)。
	logs []string
}

// maxLogLines は、/api/log で返す行の数の上限。Mirakurun の既定 (maxLogHistory) と同じにする。
const maxLogLines = 1000

var _ http.Handler = new(Server)

type tunerState struct {
	config *TunerConfig
	// channel は、受信しているチャンネル (種別とチャンネルの組)。使っていなければ nil。
	channel *ChannelRef
	users   []*streamUser
}

type streamUser struct {
	user *TunerUser
	// kick は、チューナーを奪われた利用者のストリームを止める。
	kick context.CancelFunc
	// serviceID は、受け取っているサービスの ID。
	serviceID int64
	// stalled なら、接続を切らずに、データだけを流さない。
	stalled atomic.Bool
}

// New は Server を作る。
func New(opts *Options) *Server {
	clk := opts.Clock
	if clk == nil {
		clk = new(clock.Real)
	}

	s := &Server{
		mux:         http.NewServeMux(),
		ts:          opts.TS,
		clock:       clk,
		mu:          sync.Mutex{},
		channels:    opts.Channels,
		missing:     map[int64]bool{},
		programs:    map[int64]*Program{},
		tuners:      make([]*tunerState, 0, len(opts.Tuners)),
		subscribers: map[chan *Event]struct{}{},
		cutPrevious: map[int64]chan struct{}{},
		logs:        []string{},
	}
	// 呼び出し側が持つ値を書き換えないよう、複製して持つ。
	for _, program := range opts.Programs {
		copied := *program
		s.programs[program.ID] = &copied
	}
	for _, config := range opts.Tuners {
		s.tuners = append(s.tuners, &tunerState{config: config, channel: nil, users: []*streamUser{}})
	}
	if len(s.ts) == 0 {
		s.ts = nullPackets(streamChunkSize / 188)
	}

	s.mux.HandleFunc("GET /api/version", s.handleVersion)
	s.mux.HandleFunc("GET /api/channels", s.handleChannels)
	s.mux.HandleFunc("GET /api/services", s.handleServices)
	s.mux.HandleFunc("GET /api/programs", s.handlePrograms)
	s.mux.HandleFunc("GET /api/tuners", s.handleTuners)
	s.mux.HandleFunc("GET /api/events/stream", s.handleEventsStream)
	s.mux.HandleFunc("GET /api/services/{id}/stream", s.handleServiceStream)
	s.mux.HandleFunc("GET /api/channels/{type}/{channel}/stream", s.handleChannelStream)
	s.mux.HandleFunc("GET /api/services/{id}/logo", s.handleServiceLogo)
	s.mux.HandleFunc("GET /api/log", s.handleLog)

	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// 時計のずれを再現できるよう、Date ヘッダーは偽チューナーサーバーの時計で返す。
	w.Header().Set("Date", s.clock.Now().UTC().Format(http.TimeFormat))
	if r.URL.Path != "/api/log" {
		s.log(r)
	}
	s.mux.ServeHTTP(w, r)
}

// SetTuners は、チューナーの構成を置き換え、各チューナーの tuner の update イベントを送る。
// 使っている利用者がいるチューナーを置き換えると、その利用者は外れたものとして扱う。
func (s *Server) SetTuners(configs []*TunerConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, tuner := range s.tuners {
		for _, user := range tuner.users {
			user.kick()
		}
		// 外した利用者のストリームが閉じるときに、置き換えた後のチューナーを探さないよう、利用者を空にしておく。
		tuner.users = []*streamUser{}
	}
	s.tuners = make([]*tunerState, 0, len(configs))
	for _, config := range configs {
		s.tuners = append(s.tuners, &tunerState{config: config, channel: nil, users: []*streamUser{}})
	}
	for _, tuner := range s.tunersLocked() {
		s.publishLocked("tuner", "update", tuner)
	}
}

// CutPreviousOnNextOpen は、次にサービス id のストリームを開いたときに、それまで流していた同じサービスのストリームを、データを流さずに
// 接続だけを保った状態にし、新しいストリームの応答を返した後で切る。優先度を変えて開き直した直後に、前のストリームが次のデータを届けずに
// 切れる場面を作る (#3282)。返すチャネルは、前のストリームを切ったら閉じる。1 度だけ効く。
func (s *Server) CutPreviousOnNextOpen(id int64) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	cut := make(chan struct{})
	s.cutPrevious[id] = cut

	return cut
}

// SetServiceMissing は、サービスを、サービスの一覧 (/api/services) から外すか、戻す。
// チューナーサーバーの設定から局を外したときや、スキャンし直して局が消えたときを再現する (#1973)。
func (s *Server) SetServiceMissing(id int64, missing bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if missing {
		s.missing[id] = true
	} else {
		delete(s.missing, id)
	}
}

// UpdateService は、サービスの名前を name に変え (空なら変えない)、service の update イベントを送る。
// Mirakurun 互換のチューナーサーバーは、EPG の取得が進むたびにも、名前などを変えずに service の update を送る (#2035)。
func (s *Server) UpdateService(id int64, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, channel := range s.channels {
		for _, service := range channel.Services {
			if service.ID != id {
				continue
			}
			if name != "" {
				service.Name = name
			}
			copied := *service
			copied.Channel = &ChannelRef{Type: channel.Type, Channel: channel.Channel}
			s.publishLocked("service", "update", &copied)

			return nil
		}
	}

	return fmt.Errorf("service %d not found", id)
}

// AddProgram は番組を足し、program の create イベントを送る。
func (s *Server) AddProgram(program *Program) {
	s.mu.Lock()
	defer s.mu.Unlock()

	stored := *program
	s.programs[program.ID] = &stored
	// 送ったイベントの内容が、後の変更で書き換わらないよう、別の値を送る。
	event := stored
	s.publishLocked("program", "create", &event)
}

// RescheduleProgram は番組の開始時刻と長さを変え (時間の変更)、program の update イベントを送る。
func (s *Server) RescheduleProgram(id int64, startAt time.Time, duration time.Duration) error {
	return s.updateProgram(id, func(p *Program) {
		p.StartAt = startAt.UnixMilli()
		p.Duration = duration.Milliseconds()
	})
}

// ExtendProgram は番組の長さを extra だけ延ばし (延長)、program の update イベントを送る。
func (s *Server) ExtendProgram(id int64, extra time.Duration) error {
	return s.updateProgram(id, func(p *Program) {
		p.Duration += extra.Milliseconds()
	})
}

// ChangeProgramAudios は番組の音声の構成を変え、program の update イベントを送る。
func (s *Server) ChangeProgramAudios(id int64, audios []*Audio) error {
	return s.updateProgram(id, func(p *Program) {
		p.Audios = audios
	})
}

// ChangeProgramVideo は番組の映像を変え、program の update イベントを送る。
func (s *Server) ChangeProgramVideo(id int64, video *Video) error {
	return s.updateProgram(id, func(p *Program) {
		p.Video = video
	})
}

// ChangeProgramSeries は、番組のシリーズの記述子を変え、program の update イベントを送る。nil なら返さなくする。
func (s *Server) ChangeProgramSeries(id int64, series *Series) error {
	return s.updateProgram(id, func(p *Program) {
		p.Series = series
	})
}

// ChangeProgramExtended は番組の詳細を変え、program の update イベントを送る。
func (s *Server) ChangeProgramExtended(id int64, extended map[string]string) error {
	return s.updateProgram(id, func(p *Program) {
		p.Extended = extended
	})
}

// ChangeProgramRelatedItems は、番組の関連する番組 (イベント共有とイベントリレー) を変え、program の update イベントを送る。
func (s *Server) ChangeProgramRelatedItems(id int64, items []*RelatedItem) error {
	return s.updateProgram(id, func(p *Program) {
		p.RelatedItems = items
	})
}

// AiringProgram は、サービスで時刻 at に放送している番組のコピーを返す。なければ nil を返す。
func (s *Server) AiringProgram(networkID, serviceID int, at time.Time) *Program {
	s.mu.Lock()
	defer s.mu.Unlock()

	ms := at.UnixMilli()
	for _, p := range s.programs {
		if p.NetworkID == networkID && p.ServiceID == serviceID && p.StartAt <= ms && ms < p.StartAt+p.Duration {
			copied := *p

			return &copied
		}
	}

	return nil
}

// RenameProgram は番組名を変え、program の update イベントを送る。空にすると、番組名を返さなくなる。
func (s *Server) RenameProgram(id int64, name string) error {
	return s.updateProgram(id, func(p *Program) {
		p.Name = name
	})
}

// RemoveProgram は番組を消し、program の remove イベントを送る。
func (s *Server) RemoveProgram(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.programs[id]; !ok {
		return fmt.Errorf("program %d not found", id)
	}
	delete(s.programs, id)
	// Mirakurun の remove イベントは、消した番組の ID だけを送る。
	s.publishLocked("program", "remove", map[string]int64{"id": id})

	return nil
}

// ForgetProgram は、イベントを送らずに番組を消す。
// Mirakurun は、放送予定から消えた番組を GC で消してもイベントを送らないことがある (設計書 3.3)。
func (s *Server) ForgetProgram(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.programs[id]; !ok {
		return fmt.Errorf("program %d not found", id)
	}
	delete(s.programs, id)

	return nil
}

// ForgetPrograms はイベントを送らずに、サービスの番組をすべて消す。DefaultOptions の番組がテストで足す番組と重ならないようにするのに使う。
func (s *Server) ForgetPrograms(networkID, serviceID int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	maps.DeleteFunc(s.programs, func(_ int64, program *Program) bool {
		return program.NetworkID == networkID && program.ServiceID == serviceID
	})
}

// EventSubscribers は、イベントストリームを購読している接続の数を返す。テストで購読を待つのに使う。
func (s *Server) EventSubscribers() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.subscribers)
}

// Tuners は、今のチューナーの状態を返す。
func (s *Server) Tuners() []*Tuner {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.tunersLocked()
}

// stallPrevious は、CutPreviousOnNextOpen を呼んであれば、user のほかに同じサービスを受け取っているストリームを止め、それを切る関数を返す。
// 呼んでいないか、ほかのストリームがなければ nil を返す。
func (s *Server) stallPrevious(user *streamUser) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	cut := s.cutPrevious[user.serviceID]
	if cut == nil {
		return nil
	}
	previous := []*streamUser{}
	for _, tuner := range s.tuners {
		for _, u := range tuner.users {
			if u != user && u.serviceID == user.serviceID {
				u.stalled.Store(true)
				previous = append(previous, u)
			}
		}
	}
	if len(previous) == 0 {
		return nil
	}
	delete(s.cutPrevious, user.serviceID)

	return func() {
		for _, u := range previous {
			u.kick()
		}
		close(cut)
	}
}

func (s *Server) updateProgram(id int64, update func(p *Program)) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	program, ok := s.programs[id]
	if !ok {
		return fmt.Errorf("program %d not found", id)
	}
	update(program)
	copied := *program
	s.publishLocked("program", "update", &copied)

	return nil
}

func (s *Server) publishLocked(resource, eventType string, data any) {
	event := &Event{Resource: resource, Type: eventType, Data: data, Time: s.clock.Now().UnixMilli()}
	for subscriber := range s.subscribers {
		select {
		case subscriber <- event:
		default:
			// 読むのが遅い購読者のために他を止めない。Mirakurun のイベントも取りこぼしうるので、テストで困ることはない。
		}
	}
}

func (s *Server) tunersLocked() []*Tuner {
	tuners := make([]*Tuner, 0, len(s.tuners))
	for i, state := range s.tuners {
		users := make([]*TunerUser, 0, len(state.users))
		for _, u := range state.users {
			copied := *u.user
			users = append(users, &copied)
		}
		using := state.channel != nil
		tuners = append(tuners, &Tuner{
			Index:       i,
			Name:        state.config.Name,
			Types:       slices.Clone(state.config.Types),
			Command:     "",
			PID:         0,
			Users:       users,
			IsAvailable: true,
			IsRemote:    state.config.IsRemote,
			IsFree:      !using,
			IsUsing:     using,
			IsFault:     state.config.IsFault,
		})
	}

	return tuners
}

// log は、受けたリクエストを、Mirakurun のログと同じ形 (時刻 重さ: 本文) で残す。
func (s *Server) log(r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.logs = append(s.logs, fmt.Sprintf("%s info: %s - %s %s", s.clock.Now().UTC().Format("2006-01-02T15:04:05.000Z07:00"), r.RemoteAddr, r.Method, r.URL.RequestURI()))
	if over := len(s.logs) - maxLogLines; over > 0 {
		s.logs = slices.Delete(s.logs, 0, over)
	}
}

// handleLog は、Mirakurun の /api/log と同じく、残したログをテキストで返す。
func (s *Server) handleLog(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	body := strings.Join(s.logs, "\n") + "\n"
	s.mu.Unlock()

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(body))
}

func (s *Server) handleVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, &Version{Current: versionString, Latest: versionString})
}

func (s *Server) handleChannels(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	writeJSON(w, http.StatusOK, s.channels)
}

func (s *Server) handleServices(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	services := []*Service{}
	for _, channel := range s.channels {
		for _, service := range channel.Services {
			if s.missing[service.ID] {
				continue
			}
			copied := *service
			copied.Channel = &ChannelRef{Type: channel.Type, Channel: channel.Channel}
			services = append(services, &copied)
		}
	}
	writeJSON(w, http.StatusOK, services)
}

// handleServiceLogo は、サービスのロゴの PNG を返す。Mirakurun と同じく、ロゴの画像がなければ 503 を返す。
func (s *Server) handleServiceLogo(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid service id")

		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, channel := range s.channels {
		for _, service := range channel.Services {
			if service.ID != id {
				continue
			}
			if service.Logo == nil {
				writeError(w, http.StatusServiceUnavailable, "logo data is unavailable")

				return
			}
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "public, max-age=86400")
			_, _ = w.Write(service.Logo)

			return
		}
	}
	writeError(w, http.StatusNotFound, "service not found")
}

func (s *Server) handlePrograms(w http.ResponseWriter, r *http.Request) {
	// Mirakurun と同じく、networkId、serviceId、eventId で絞り込める。
	filters := map[string]func(p *Program) int{
		"networkId": func(p *Program) int { return p.NetworkID },
		"serviceId": func(p *Program) int { return p.ServiceID },
		"eventId":   func(p *Program) int { return p.EventID },
	}
	wants := map[string]int{}
	for key := range filters {
		raw := r.URL.Query().Get(key)
		if raw == "" {
			continue
		}
		v, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, key+" must be an integer")

			return
		}
		wants[key] = v
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	programs := []*Program{}
	for _, id := range slices.Sorted(maps.Keys(s.programs)) {
		program := s.programs[id]
		matched := true
		for key, want := range wants {
			if filters[key](program) != want {
				matched = false
			}
		}
		if matched {
			copied := *program
			programs = append(programs, &copied)
		}
	}
	writeJSON(w, http.StatusOK, programs)
}

func (s *Server) handleTuners(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.Tuners())
}

// handleEventsStream は Mirakurun のイベントストリームを再現する。
// SSE でも NDJSON でもなく、最初に "[" を送り、その後はイベントの JSON と "," を改行で区切って送り続け、配列を閉じない。
func (s *Server) handleEventsStream(w http.ResponseWriter, r *http.Request) {
	resource := r.URL.Query().Get("resource")
	eventType := r.URL.Query().Get("type")

	events := make(chan *Event, 64)
	s.mu.Lock()
	s.subscribers[events] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subscribers, events)
		s.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	write := func(b []byte) bool {
		if _, err := w.Write(b); err != nil {
			return false
		}
		if flusher != nil {
			flusher.Flush()
		}

		return true
	}
	if !write([]byte("[\n")) {
		return
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case event := <-events:
			if (resource != "" && resource != event.Resource) || (eventType != "" && eventType != event.Type) {
				continue
			}
			b, err := json.Marshal(event)
			if err != nil {
				return
			}
			if !write(append(b, "\n,\n"...)) {
				return
			}
		}
	}
}

// handleServiceStream は、サービスのストリームを流す。チューナーを確保できなければ 503 を返す。
func (s *Server) handleServiceStream(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid service id")

		return
	}
	s.stream(w, r, id)
}

// handleChannelStream は、チャンネルのストリームを流す。チャンネルの最初のサービスと同じチューナーを使い、同じ TS を流す。
func (s *Server) handleChannelStream(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	var id int64
	found := false
	for _, channel := range s.channels {
		if channel.Type == r.PathValue("type") && channel.Channel == r.PathValue("channel") && len(channel.Services) > 0 {
			id, found = channel.Services[0].ID, true

			break
		}
	}
	s.mu.Unlock()
	if !found {
		writeError(w, http.StatusNotFound, "channel not found")

		return
	}
	s.stream(w, r, id)
}

// stream は、サービス id のチューナーを確保して、TS を流し続ける。
func (s *Server) stream(w http.ResponseWriter, r *http.Request, id int64) {
	var err error
	priority := 0
	if raw := r.Header.Get(priorityHeader); raw != "" {
		priority, err = strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, priorityHeader+" must be an integer")

			return
		}
	}

	ctx, kick := context.WithCancel(r.Context())
	defer kick()
	user := &streamUser{
		user: &TunerUser{ID: r.RemoteAddr, Priority: priority, Agent: r.UserAgent()},
		kick: kick, serviceID: id, stalled: atomic.Bool{},
	}
	release, err := s.acquire(id, user)
	if errors.Is(err, errServiceNotFound) {
		writeError(w, http.StatusNotFound, err.Error())

		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())

		return
	}
	defer release()

	if cut := s.stallPrevious(user); cut != nil {
		time.Sleep(cutOpenDelay)
		time.AfterFunc(cutDelay, cut)
	}

	w.Header().Set("Content-Type", "video/MP2T")
	// Mirakurun と同じく、/api/tuners の利用者の ID を返す (#1467)。
	w.Header().Set("X-Mirakurun-Tuner-User-ID", user.user.ID)
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)

	data := s.tsOf(id)
	ticker := time.NewTicker(streamInterval)
	defer ticker.Stop()
	for offset := 0; ; {
		select {
		case <-ctx.Done():
			// 接続が切れたか、チューナーを奪われた。
			return
		case <-ticker.C:
		}
		if user.stalled.Load() {
			continue
		}

		end := min(offset+streamChunkSize, len(data))
		if _, err := w.Write(data[offset:end]); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
		offset = end % len(data)
	}
}

var (
	errServiceNotFound  = errors.New("service not found")
	errNoAvailableTuner = errors.New("no available tuners")
)

// acquire は、サービスを受信できるチューナーを Mirakurun と同じ順で選び、user を載せる。
//
//  1. 同じチャンネルを受信しているチューナーに相乗りする
//  2. 空いているチューナーを使う
//  3. 優先度が 0 以上なら、利用者の最高の優先度が自分より低いチューナーを、低い順に奪う
//
// 返す関数で、チューナーから user を外す。
func (s *Server) acquire(serviceID int64, user *streamUser) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	channel := s.channelOfLocked(serviceID)
	if channel == nil {
		return nil, fmt.Errorf("%w: %d", errServiceNotFound, serviceID)
	}

	candidates := []*tunerState{}
	for _, state := range s.tuners {
		if slices.Contains(state.config.Types, channel.Type) {
			candidates = append(candidates, state)
		}
	}

	tuner := pickTuner(candidates, channel, user.user.Priority)
	if tuner == nil {
		return nil, errNoAvailableTuner
	}
	if tuner.channel == nil || *tuner.channel != *channel {
		// 奪う場合は、今の利用者のストリームを止める。
		for _, u := range tuner.users {
			u.kick()
		}
		tuner.users = []*streamUser{}
		tuner.channel = channel
	}
	tuner.users = append(tuner.users, user)
	s.publishLocked("tuner", "update", s.tunersLocked()[slices.Index(s.tuners, tuner)])

	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()

		index := slices.Index(tuner.users, user)
		if index < 0 {
			// 奪われたときは、すでに外れている。
			return
		}
		tuner.users = slices.Delete(tuner.users, index, index+1)
		if len(tuner.users) == 0 {
			tuner.channel = nil
		}
		s.publishLocked("tuner", "update", s.tunersLocked()[slices.Index(s.tuners, tuner)])
	}, nil
}

func pickTuner(candidates []*tunerState, channel *ChannelRef, priority int) *tunerState {
	for _, state := range candidates {
		if state.channel != nil && *state.channel == *channel {
			return state
		}
	}
	for _, state := range candidates {
		if state.channel == nil {
			return state
		}
	}
	if priority < 0 {
		return nil
	}

	var lowest *tunerState
	for _, state := range candidates {
		if p := state.priority(); p < priority && (lowest == nil || p < lowest.priority()) {
			lowest = state
		}
	}

	return lowest
}

// priority は、利用者の中で最も高い優先度を返す。
// 利用者がいなければ -2 を返す。Mirakurun の TunerDevice#getPriority と同じ値にしている。
func (t *tunerState) priority() int {
	highest := -2
	for _, u := range t.users {
		highest = max(highest, u.user.Priority)
	}

	return highest
}

func (s *Server) channelOfLocked(serviceID int64) *ChannelRef {
	for _, channel := range s.channels {
		for _, service := range channel.Services {
			if service.ID == serviceID {
				return &ChannelRef{Type: channel.Type, Channel: channel.Channel}
			}
		}
	}

	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "failed to encode the response", http.StatusInternalServerError)

		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
}

func writeError(w http.ResponseWriter, status int, reason string) {
	writeJSON(w, status, map[string]any{"code": status, "reason": reason})
}

// tsOf は、サービス id のストリームで流す TS を返す。サービスに TS がなければ、Options.TS を返す。
func (s *Server) tsOf(id int64) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, channel := range s.channels {
		for _, service := range channel.Services {
			if service.ID == id && len(service.TS) > 0 {
				return service.TS
			}
		}
	}

	return s.ts
}

// Scramble は、TS ts のうち、PID が pids のパケットのペイロードをスクランブルされたものとしてマークを付けた複製を返す (#1517)。
// transport_scrambling_control を 0b10 (偶数側の暗号鍵) にするだけで、ペイロードは書き換えない。
// 合成した TS で、チューナーサーバーの B-CAS カードが読めていないときの TS を真似るのに使う。
func Scramble(ts []byte, pids ...uint16) []byte {
	scrambled := bytes.Clone(ts)
	for offset := 0; offset+188 <= len(scrambled); offset += 188 {
		packet := scrambled[offset : offset+188]
		pid := uint16(packet[1]&0x1F)<<8 | uint16(packet[2])
		if packet[0] != 0x47 || packet[3]&0x10 == 0 || !slices.Contains(pids, pid) {
			continue
		}
		packet[3] = packet[3]&0x3F | 0x80
	}

	return scrambled
}

// nullPackets は、n 個の null パケット (PID 0x1FFF) からなる TS を作る。
func nullPackets(n int) []byte {
	ts := make([]byte, 0, n*188)
	for range n {
		packet := make([]byte, 188)
		packet[0] = 0x47
		packet[1] = 0x1F
		packet[2] = 0xFF
		packet[3] = 0x10
		for i := 4; i < len(packet); i++ {
			packet[i] = 0xFF
		}
		ts = append(ts, packet...)
	}

	return ts
}
